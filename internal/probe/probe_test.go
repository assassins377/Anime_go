package probe

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"goanime/internal/mediajob"
	"goanime/internal/mediasrc"
)

const okJSON = `{"streams":[{"codec_type":"video","codec_name":"h264","width":1280,"height":720,"avg_frame_rate":"24000/1001"},
{"codec_type":"audio","codec_name":"aac"},{"codec_type":"audio","codec_name":"aac"}],
"format":{"format_name":"mov,mp4,m4a,3gp,3g2,mj2","duration":"1420.52","tags":{"title":"<script>"}}}`

func TestAnalyze(t *testing.T) {
	s, err := Analyze([]byte(okJSON), mediasrc.MP4)
	if err != nil {
		t.Fatal(err)
	}
	if s.Width != 1280 || s.Height != 720 || s.VideoCodec != "h264" || s.AudioTracks != 2 || len(s.AudioCodecs) != 1 || s.DurationS != 1420.5 || s.FPS != 23.976 {
		t.Fatalf("сводка: %+v", s)
	}
	for name, c := range map[string]struct{ json, container, want string }{
		"сигнатура":    {okJSON, mediasrc.Matroska, "не совпадает"},
		"нет видео":    {`{"streams":[{"codec_type":"audio","codec_name":"aac"}],"format":{"format_name":"mov,mp4","duration":"10"}}`, mediasrc.MP4, "нет видеопотока"},
		"кодек":        {`{"streams":[{"codec_type":"video","codec_name":"gif","width":640,"height":480}],"format":{"format_name":"mov,mp4","duration":"10"}}`, mediasrc.MP4, "кодек"},
		"кадр":         {`{"streams":[{"codec_type":"video","codec_name":"h264","width":16000,"height":480}],"format":{"format_name":"mov,mp4","duration":"10"}}`, mediasrc.MP4, "размер кадра"},
		"длительность": {`{"streams":[{"codec_type":"video","codec_name":"h264","width":640,"height":480}],"format":{"format_name":"matroska,webm","duration":"99999"}}`, mediasrc.Matroska, "длительность"},
		"мусор":        {`<html>`, mediasrc.MP4, "не распознан"},
	} {
		_, err := Analyze([]byte(c.json), c.container)
		var p mediajob.Permanent
		if !errors.As(err, &p) || !strings.Contains(p.Msg, c.want) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func tools(t *testing.T) Tools {
	t.Helper()
	fp, e1 := exec.LookPath("ffprobe")
	fm, e2 := exec.LookPath("ffmpeg")
	if e1 != nil || e2 != nil {
		if os.Getenv("REQUIRE_FFMPEG") == "1" {
			t.Fatal("ffmpeg/ffprobe не найдены, а REQUIRE_FFMPEG=1")
		}
		t.Skip("нет ffmpeg/ffprobe")
	}
	return Tools{FFprobe: fp, FFmpeg: fm}
}

// TestCheckRealFiles — настоящие файлы, сгенерированные ffmpeg (тестовая таблица, без сторонних материалов).
func TestCheckRealFiles(t *testing.T) {
	tl := tools(t)
	dir := t.TempDir()
	gen := func(name string, args ...string) string {
		p := filepath.Join(dir, name)
		a := append([]string{"-v", "error", "-y"}, args...)
		if out, err := exec.Command(tl.FFmpeg, append(a, p)...).CombinedOutput(); err != nil {
			t.Fatalf("ffmpeg %s: %v %s", name, err, out)
		}
		return p
	}
	mp4 := gen("ok.mp4", "-f", "lavfi", "-i", "testsrc=size=320x240:rate=25:duration=3", "-f", "lavfi", "-i", "sine=duration=3",
		"-c:v", "mpeg4", "-c:a", "aac", "-shortest")
	ctx := context.Background()
	s, err := tl.Check(ctx, mp4, mediasrc.MP4)
	if err != nil || s.Width != 320 || s.AudioTracks != 1 || s.DurationS < 2.9 {
		t.Fatalf("корректный файл: %+v %v", s, err)
	}
	mkv := gen("ok.mkv", "-f", "lavfi", "-i", "testsrc=size=320x240:rate=25:duration=2", "-c:v", "mpeg4")
	if _, err := tl.Check(ctx, mkv, mediasrc.Matroska); err != nil {
		t.Fatalf("mkv: %v", err)
	}
	if _, err := tl.Check(ctx, mkv, mediasrc.MP4); !isPermanent(err) {
		t.Fatalf("подмена контейнера: %v", err)
	}
	// Повреждённый: середина файла забита мусором — декодирование падает.
	b, _ := os.ReadFile(mp4)
	for i := len(b) / 4; i < len(b)*3/4; i++ {
		b[i] = byte(i * 7)
	}
	broken := filepath.Join(dir, "broken.mp4")
	_ = os.WriteFile(broken, b, 0o600)
	if _, err := tl.Check(ctx, broken, mediasrc.MP4); !isPermanent(err) {
		t.Fatalf("повреждённый файл: %v", err)
	}
	// Плейлист со ссылкой на чужой файл: протоколы кроме file запрещены, такой вход не видео.
	m3u := filepath.Join(dir, "evil.mp4")
	_ = os.WriteFile(m3u, []byte("#EXTM3U\n#EXTINF:1,\nhttp://127.0.0.1:1/x.ts\nfile:///etc/passwd\n"), 0o600)
	if _, err := tl.Check(ctx, m3u, mediasrc.MP4); !isPermanent(err) {
		t.Fatalf("плейлист: %v", err)
	}
	// Отмена контекста — не ошибка входных данных.
	cctx, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := tl.Check(cctx, mp4, mediasrc.MP4); isPermanent(err) || err == nil {
		t.Fatalf("отмена: %v", err)
	}
	if _, err := tl.Check(ctx, "relative.mp4", mediasrc.MP4); err == nil {
		t.Fatal("относительный путь принят")
	}
}

func isPermanent(err error) bool {
	var p mediajob.Permanent
	return errors.As(err, &p)
}
