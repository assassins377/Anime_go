package hls

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"goanime/internal/probe"
)

func names(ps []Profile) string {
	var n []string
	for _, p := range ps {
		n = append(n, p.Name)
	}
	return strings.Join(n, ",")
}

func TestPlanNoUpscale(t *testing.T) {
	for h, want := range map[int]string{240: "480p", 480: "480p", 719: "480p", 720: "480p,720p", 1080: "480p,720p", 2160: "480p,720p"} {
		if got := names(Plan(h)); got != want {
			t.Errorf("Plan(%d) = %s, want %s", h, got, want)
		}
	}
}

func TestTimeout(t *testing.T) {
	if Timeout(0) != MinTimeout || Timeout(60) != MinTimeout+4*time.Minute || Timeout(6*3600) != MaxTimeout {
		t.Fatal(Timeout(0), Timeout(60), Timeout(6*3600))
	}
}

func TestArgs(t *testing.T) {
	a := strings.Join(Args("/m/sources/k", "/m/hls/.tmp-x", Profiles, true, nil, 1), " ")
	for _, w := range []string{"-protocol_whitelist file", "-i file:/m/sources/k", "split=2[s0][s1]", "scale=-2:'trunc(min(480,ih)/2)*2'",
		"scale=-2:'trunc(min(720,ih)/2)*2'", "-b:v:0 1000k", "-b:v:1 2500k", "-c:v libx264", "-threads 1", "-hls_playlist_type vod", "-hls_segment_type fmp4",
		"-var_stream_map v:0,a:0,name:480p v:1,a:1,name:720p", "-map_metadata -1", "/m/hls/.tmp-x/%v/index.m3u8", "-map 0:a:0"} {
		if !strings.Contains(a, w) {
			t.Errorf("нет %q в %s", w, a)
		}
	}
	if a := strings.Join(Args("/i", "/o", Profiles[:1], false, nil, 2), " "); strings.Contains(a, "0:a") || strings.Contains(a, "-c:a") ||
		!strings.Contains(a, "-var_stream_map v:0,name:480p") {
		t.Errorf("без звука: %s", a)
	}
}

func TestCheckPlaylist(t *testing.T) {
	d := t.TempDir()
	p := filepath.Join(d, "index.m3u8")
	write := func(s string) { _ = os.WriteFile(p, []byte(s), 0o600) }
	_ = os.WriteFile(filepath.Join(d, "seg_00000.ts"), []byte("x"), 0o600)
	_ = os.WriteFile(filepath.Join(d, "init_0.mp4"), []byte("x"), 0o600)
	write("#EXTM3U\n#EXT-X-MAP:URI=\"init_0.mp4\"\n#EXTINF:6,\nseg_00000.ts\n#EXT-X-ENDLIST\n")
	if err := checkPlaylist(p); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"#EXTM3U\n#EXTINF:6,\nseg_00000.ts\n", "#EXTM3U\n#EXT-X-ENDLIST\n",
		"#EXTM3U\n#EXTINF:6,\nseg_00001.ts\n#EXT-X-ENDLIST\n", "#EXTM3U\n#EXTINF:6,\n../x.ts\n#EXT-X-ENDLIST\n",
		"#EXTM3U\n#EXT-X-MAP:URI=\"init_9.mp4\"\n#EXTINF:6,\nseg_00000.ts\n#EXT-X-ENDLIST\n", "#EXTM3U\n#EXT-X-MAP:URI=\"../e.mp4\"\n#EXTINF:6,\nseg_00000.ts\n#EXT-X-ENDLIST\n"} {
		write(bad)
		if checkPlaylist(p) == nil {
			t.Errorf("принят плохой плейлист %q", bad)
		}
	}
}

func TestStoreRemoveAndCleanTemp(t *testing.T) {
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	k := strings.Repeat("a", 32)
	_ = os.MkdirAll(filepath.Join(s.Dir, k, "480p"), 0o750)
	_ = os.MkdirAll(filepath.Join(s.Dir, ".tmp-"+k), 0o750)
	s.CleanTemp()
	if _, err := os.Stat(filepath.Join(s.Dir, ".tmp-"+k)); !os.IsNotExist(err) {
		t.Fatal("временный каталог остался")
	}
	if err := s.Remove("../x"); err != nil {
		t.Fatal(err)
	}
	if err := s.Remove(k); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(s.Dir, k)); !os.IsNotExist(err) {
		t.Fatal("каталог не удалён")
	}
}

// TestBuildOddHeight — исходник ниже 480 строк с нечётной высотой (322×241, yuv444p) нарезается:
// высота округляется вниз до чётной, иначе libx264 отказывается кодировать.
func TestBuildOddHeight(t *testing.T) {
	fp, e1 := exec.LookPath("ffprobe")
	fm, e2 := exec.LookPath("ffmpeg")
	if e1 != nil || e2 != nil {
		if os.Getenv("REQUIRE_FFMPEG") == "1" {
			t.Fatal("ffmpeg/ffprobe не найдены, а REQUIRE_FFMPEG=1")
		}
		t.Skip("нет ffmpeg/ffprobe")
	}
	dir := t.TempDir()
	in := filepath.Join(dir, "odd.mp4")
	if out, err := exec.Command(fm, "-v", "error", "-f", "lavfi", "-i", "testsrc=size=322x241:rate=25", "-t", "2",
		"-pix_fmt", "yuv444p", "-c:v", "libx264", in).CombinedOutput(); err != nil {
		t.Fatalf("генерация: %v %s", err, out)
	}
	st, err := Open(filepath.Join(dir, "hls"))
	if err != nil {
		t.Fatal(err)
	}
	res, err := st.Build(context.Background(), probe.Tools{FFprobe: fp, FFmpeg: fm}, in, probe.Summary{Height: 241, DurationS: 2}, 1)
	if err != nil {
		t.Fatalf("нарезка нечётной высоты: %v", err)
	}
	if res.ProfileNames() != "480p" || res.Bytes == 0 {
		t.Fatalf("результат: %+v", res)
	}
}
