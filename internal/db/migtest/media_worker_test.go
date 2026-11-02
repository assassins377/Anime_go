package migtest

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"goanime/internal/manage"
	"goanime/internal/mediasrc"
	"goanime/internal/probe"
	"goanime/internal/worker"
)

func ffTools(t *testing.T) probe.Tools {
	t.Helper()
	fp, e1 := exec.LookPath("ffprobe")
	fm, e2 := exec.LookPath("ffmpeg")
	if e1 != nil || e2 != nil {
		if os.Getenv("REQUIRE_FFMPEG") == "1" {
			t.Fatal("ffmpeg/ffprobe не найдены, а REQUIRE_FFMPEG=1")
		}
		t.Skip("нет ffmpeg/ffprobe")
	}
	return probe.Tools{FFprobe: fp, FFmpeg: fm}
}

func (m mediaEnv) newWorker(t *testing.T, tl probe.Tools) *worker.Worker {
	return &worker.Worker{DB: m.worker, Name: "test:1", Store: m.store, Tools: tl, Poll: 50 * time.Millisecond,
		Log: slog.New(slog.NewTextHandler(io.Discard, nil)), ExtendEvery: 50 * time.Millisecond}
}

// TestMediaWorkerEndToEnd — под ролью goanime_worker: корректный файл → succeeded и сводка;
// повреждённый → failed без повторов; отмена из админки посреди обработки прерывает проверку.
func TestMediaWorkerEndToEnd(t *testing.T) {
	tl := ffTools(t)
	m := newMediaEnv(t)
	ctx := m.ctx
	dir := t.TempDir()
	good := filepath.Join(dir, "good.mp4")
	if out, err := exec.Command(tl.FFmpeg, "-v", "error", "-y", "-f", "lavfi", "-i", "testsrc=size=320x240:rate=25:duration=40",
		"-c:v", "mpeg4", "-q:v", "2", good).CombinedOutput(); err != nil {
		t.Fatalf("ffmpeg: %v %s", err, out)
	}
	res, err := m.cli.ImportSource(ctx, cli, m.episode, good, false, mediasrc.DefaultBytes)
	if err != nil {
		t.Fatal(err)
	}
	w := m.newWorker(t, tl)
	if did, err := w.Once(ctx); !did || err != nil {
		t.Fatalf("Once: %v %v", did, err)
	}
	if st, _ := m.state(t, res.JobID); st != "succeeded" {
		t.Fatalf("корректный файл: %s", st)
	}
	es, err := m.app.EpisodeSource(ctx, m.episode)
	if err != nil {
		t.Fatal(err)
	}
	var sum probe.Summary
	if err := json.Unmarshal(es.Probe, &sum); err != nil || sum.Width != 320 || sum.VideoCodec != "mpeg4" || sum.DurationS < 39 {
		t.Fatalf("сводка: %s %v", es.Probe, err)
	}
	if did, _ := w.Once(ctx); did {
		t.Fatal("пустая очередь, а задача взята")
	}

	// Повреждённый файл (с правильной сигнатурой): failed сразу, без backoff.
	b, _ := os.ReadFile(good)
	for i := len(b) / 4; i < len(b)*3/4; i++ {
		b[i] = byte(i * 7)
	}
	broken := filepath.Join(dir, "broken.mp4")
	_ = os.WriteFile(broken, b, 0o600)
	res2, err := m.cli.ImportSource(ctx, cli, m.episode, broken, true, mediasrc.DefaultBytes)
	if err != nil {
		t.Fatal(err)
	}
	if did, err := w.Once(ctx); !did || err != nil {
		t.Fatal(did, err)
	}
	st, at := m.state(t, res2.JobID)
	var lastErr string
	_ = m.owner.QueryRow(ctx, `SELECT last_error FROM media_jobs WHERE id = $1`, res2.JobID).Scan(&lastErr)
	if st != "failed" || at != 1 || lastErr == "" {
		t.Fatalf("повреждённый: %s попыток %d %q", st, at, lastErr)
	}

	// Отмена посреди обработки: проверка ждёт, пока её не прервут; продление аренды замечает отмену.
	res3, err := m.cli.ImportSource(ctx, cli, m.episode, good, true, mediasrc.DefaultBytes)
	if err != nil {
		t.Fatal(err)
	}
	started := make(chan struct{})
	w.Check = func(c context.Context, _, _ string) (probe.Summary, error) {
		close(started)
		<-c.Done()
		return probe.Summary{}, c.Err()
	}
	done := make(chan struct{})
	go func() { _, _ = w.Once(ctx); close(done) }()
	<-started
	if _, err := m.app.CancelJob(ctx, manage.Actor{ID: 1, Name: "owner"}, res3.JobID); err != nil {
		t.Fatal(err)
	}
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("воркер не прервал отменённую задачу")
	}
	if st, _ := m.state(t, res3.JobID); st != "cancelled" {
		t.Fatalf("после отмены: %s (воркер перезаписал состояние?)", st)
	}

	// Остановка воркера посреди задачи: задача сразу возвращается в очередь.
	if _, err := m.app.RetryJob(ctx, manage.Actor{ID: 1, Name: "owner"}, res3.JobID); err != nil {
		t.Fatal(err)
	}
	started = make(chan struct{})
	wctx, stop := context.WithCancel(ctx)
	done = make(chan struct{})
	go func() { _, _ = w.Once(wctx); close(done) }()
	<-started
	stop()
	<-done
	var runIn float64
	_ = m.owner.QueryRow(ctx, `SELECT extract(epoch FROM run_after - now()) FROM media_jobs WHERE id = $1`, res3.JobID).Scan(&runIn)
	if st, _ := m.state(t, res3.JobID); st != "queued" || runIn > 1 {
		t.Fatalf("после остановки: %s, через %.1f с", st, runIn)
	}
}
