package migtest

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"goanime/internal/hls"
	"goanime/internal/manage"
	"goanime/internal/mediasrc"
)

// TestMediaHLSEndToEnd — L2, этап 6 (ADR 0012), под ролью goanime_worker с настоящим ffmpeg:
// импорт → проверка → автоматическая постановка hls → два профиля → результат в БД;
// «Ошибки обработки»: failed виден в фильтре, «Повторить» (журнал) пересобирает HLS, прежний каталог удаляется.
func TestMediaHLSEndToEnd(t *testing.T) {
	tl := ffTools(t)
	m := newMediaEnv(t)
	ctx := m.ctx
	dir := t.TempDir()
	src := filepath.Join(dir, "src.mp4")
	if out, err := exec.Command(tl.FFmpeg, "-v", "error", "-y", "-f", "lavfi", "-i", "testsrc=size=1280x720:rate=25:duration=12",
		"-f", "lavfi", "-i", "sine=frequency=440:duration=12", "-c:v", "mpeg4", "-q:v", "2", "-c:a", "aac", "-shortest", src).CombinedOutput(); err != nil {
		t.Fatalf("ffmpeg: %v %s", err, out)
	}
	if fi, _ := os.Stat(src); fi.Size() < mediasrc.MinBytes {
		t.Fatalf("тестовый файл меньше 1 МиБ: %d", fi.Size())
	}
	res, err := m.cli.ImportSource(ctx, cli, m.episode, src, false, mediasrc.DefaultBytes)
	if err != nil {
		t.Fatal(err)
	}
	store, err := hls.Open(filepath.Join(t.TempDir(), "hls"))
	if err != nil {
		t.Fatal(err)
	}
	w := m.newWorker(t, tl)
	w.HLS = store

	// Функция постановки отказывает, пока проверка не прошла.
	var early int64
	if err := m.worker.QueryRow(ctx, `SELECT COALESCE(media_enqueue_hls($1), 0)`, res.SourceID).Scan(&early); err != nil || early != 0 {
		t.Fatalf("hls до проверки: %d %v", early, err)
	}
	if did, err := w.Once(ctx); !did || err != nil { // probe
		t.Fatal(did, err)
	}
	var hlsJob int64
	if err := m.owner.QueryRow(ctx, `SELECT id FROM media_jobs WHERE source_id = $1 AND kind = 'hls' AND state = 'queued'`, res.SourceID).Scan(&hlsJob); err != nil {
		t.Fatalf("hls не поставлен после проверки: %v", err)
	}
	if did, err := w.Once(ctx); !did || err != nil { // hls
		t.Fatal(did, err)
	}
	if st, _ := m.state(t, hlsJob); st != "succeeded" {
		var le string
		_ = m.owner.QueryRow(ctx, `SELECT coalesce(last_error, '') FROM media_jobs WHERE id = $1`, hlsJob).Scan(&le)
		t.Fatalf("hls: %s %s", st, le)
	}
	key1 := checkHLS(t, m, store, res.SourceID)
	// ADR 0015: без действующих прав просмотра нет, даже у опубликованного эпизода с готовым HLS.
	if _, err := m.app.PlayableHLS(ctx, m.episode, ""); !errors.Is(err, manage.ErrNotFound) {
		t.Fatalf("просмотр без прав: %v", err)
	}
	grantRights(t, m)
	// Просмотр (ADR 0013, роль приложения): ключ только у опубликованного эпизода с готовым HLS.
	if k, err := m.app.PlayableHLS(ctx, m.episode, ""); err != nil || k != key1 {
		t.Fatalf("PlayableHLS: %q %v", k, err)
	}
	if _, err := m.owner.Exec(ctx, `UPDATE episodes SET status = 'draft', published_at = NULL WHERE id = $1`, m.episode); err != nil {
		t.Fatal(err)
	}
	if _, err := m.app.PlayableHLS(ctx, m.episode, ""); !errors.Is(err, manage.ErrNotFound) {
		t.Fatalf("черновик отдаётся: %v", err)
	}
	if _, err := m.owner.Exec(ctx, `UPDATE episodes SET status = 'published', published_at = now() WHERE id = $1`, m.episode); err != nil {
		t.Fatal(err)
	}
	es, err := m.app.EpisodeSource(ctx, m.episode)
	if err != nil || es.JobKind != "hls" || es.HlsProfiles.String != "480p,720p" || !es.HlsAt.Valid {
		t.Fatalf("исходник в админке: %+v %v", es, err)
	}

	// «Ошибки обработки» и «Повторить».
	if _, err := m.owner.Exec(ctx, `UPDATE media_jobs SET state = 'failed', last_error = 'тест', finished_at = now() WHERE id = $1`, hlsJob); err != nil {
		t.Fatal(err)
	}
	failed, err := m.app.MediaJobs(ctx, true)
	if err != nil || len(failed) != 1 || failed[0].ID != hlsJob {
		t.Fatalf("фильтр ошибок: %+v %v", failed, err)
	}
	if _, err := m.app.RetryJob(ctx, manage.Actor{ID: 1, Name: "owner"}, hlsJob); err != nil {
		t.Fatal(err)
	}
	var audited int
	_ = m.owner.QueryRow(ctx, `SELECT count(*) FROM admin_audit_log WHERE action = 'media.job_retry' AND object_id = $1`, hlsJob).Scan(&audited)
	if audited != 1 {
		t.Fatalf("повтор не в журнале: %d", audited)
	}
	if did, err := w.Once(ctx); !did || err != nil {
		t.Fatal(did, err)
	}
	key2 := checkHLS(t, m, store, res.SourceID)
	if key2 == key1 {
		t.Fatal("ключ не сменился")
	}
	if _, err := os.Stat(filepath.Join(store.Dir, key1)); !os.IsNotExist(err) {
		t.Fatal("прежний каталог HLS не удалён")
	}
	if ents, _ := os.ReadDir(store.Dir); len(ents) != 1 {
		t.Fatalf("лишнее в каталоге HLS: %d", len(ents))
	}
}

func checkHLS(t *testing.T, m mediaEnv, store *hls.Store, sourceID int64) string {
	t.Helper()
	var key, profiles string
	var bytes int64
	if err := m.owner.QueryRow(m.ctx, `SELECT hls_key, hls_profiles, hls_bytes FROM media_sources WHERE id = $1`, sourceID).Scan(&key, &profiles, &bytes); err != nil {
		t.Fatal(err)
	}
	if profiles != "480p,720p" || bytes <= 0 {
		t.Fatalf("hls: %s %d", profiles, bytes)
	}
	master, err := os.ReadFile(filepath.Join(store.Dir, key, "master.m3u8"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Count(string(master), "#EXT-X-STREAM-INF") != 2 || !strings.Contains(string(master), "RESOLUTION=854x480") ||
		!strings.Contains(string(master), "RESOLUTION=1280x720") {
		t.Fatalf("master.m3u8:\n%s", master)
	}
	for _, p := range []string{"480p", "720p"} {
		pl, err := os.ReadFile(filepath.Join(store.Dir, key, p, "index.m3u8"))
		if err != nil || !strings.Contains(string(pl), "#EXT-X-ENDLIST") || !strings.Contains(string(pl), "#EXT-X-PLAYLIST-TYPE:VOD") ||
			!strings.Contains(string(pl), "#EXT-X-MAP:URI=") || !strings.Contains(string(pl), ".m4s") {
			t.Fatalf("%s: %v\n%s", p, err, pl)
		}
	}
	return key
}
