package hls

import (
	"context"
	"encoding/binary"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"goanime/internal/mediasrc"
	"goanime/internal/probe"
)

func TestArgsAltAudio(t *testing.T) {
	alt := []probe.Track{{Index: 0, Lang: "ja"}, {Index: 2, Lang: "ru", Default: true}}
	a := strings.Join(Args("/i", "/o", Profiles, true, alt, 1), " ")
	for _, w := range []string{"-map 0:a:0 -b:a:0 128k", "-map 0:a:2 -b:a:1 128k",
		"-var_stream_map v:0,name:480p,agroup:aud v:1,name:720p,agroup:aud a:0,agroup:aud,name:a0,language:ja a:1,agroup:aud,name:a1,language:ru,default:yes", "-c:a aac"} {
		if !strings.Contains(a, w) {
			t.Errorf("нет %q в %s", w, a)
		}
	}
	if strings.Count(a, "-map 0:a") != 2 {
		t.Errorf("звук не должен попадать в профили: %s", a)
	}
}

func TestAltAudioAndLabels(t *testing.T) {
	one := probe.Summary{Audio: []probe.Track{{Lang: "ja"}}}
	if AltAudio(one) != nil {
		t.Fatal("одна дорожка — прежняя раскладка")
	}
	many := probe.Summary{}
	for i := range 6 {
		many.Audio = append(many.Audio, probe.Track{Index: i, Lang: "ru"})
	}
	if len(AltAudio(many)) != MaxAudioRenditions {
		t.Fatal("предел дорожек")
	}
	got := strings.Join(Labels([]probe.Track{{Lang: "ru"}, {Lang: "ru"}, {Lang: ""}, {Lang: "xx"}}, "Дорожка"), "|")
	if got != "Русский|Русский 2|Дорожка 3|Дорожка 4" {
		t.Fatal(got)
	}
	for in, want := range map[string]string{"jpn": "ja", "RUS": "ru", "en": "en", "und": "", `ru"`: "", "a,b": "", "../x": "", "fil": "fil", "": ""} {
		if probe.Lang(in) != want {
			t.Errorf("Lang(%q)=%q", in, probe.Lang(in))
		}
	}
}

func TestSanitizeVTT(t *testing.T) {
	in := "\xef\xbb\xbfWEBVTT\r\n\r\nSTYLE\r\n::cue { color: red }\r\n\r\n1\r\n00:00:01.000 --> 00:00:02.000 align:start\r\n<b>Жирный</b> & <script>alert(1)</script>\r\n\xff\r\n\r\nNOTE комментарий\r\n\r\n00:01.000 --> 00:02.500\r\n&lt;i&gt;\r\n\r\nмусор без таймкода\r\n"
	out, err := SanitizeVTT([]byte(in))
	if err != nil {
		t.Fatal(err)
	}
	s := string(out)
	want := "WEBVTT\n\n00:00:01.000 --> 00:00:02.000\nЖирный &amp; alert(1)\n\uFFFD\n\n00:01.000 --> 00:02.500\n&lt;i&gt;\n"
	if s != want {
		t.Fatalf("%q", s)
	}
	for _, bad := range []string{"", "SRT\n", "WEBVTT\n\nNOTE x\n", strings.Repeat("x", MaxVTTBytes+1)} {
		if _, err := SanitizeVTT([]byte(bad)); err == nil {
			t.Errorf("принят %q", bad[:min(len(bad), 20)])
		}
	}
}

func TestCheckMasterRejectsForeignURIs(t *testing.T) {
	dir := t.TempDir()
	os.MkdirAll(filepath.Join(dir, "480p"), 0o750)
	os.WriteFile(filepath.Join(dir, "480p", "index.m3u8"), []byte("x"), 0o640)
	for body, ok := range map[string]bool{
		"#EXTM3U\n#EXT-X-STREAM-INF:BANDWIDTH=1\n480p/index.m3u8\n":                                                          true,
		"#EXTM3U\n#EXT-X-STREAM-INF:BANDWIDTH=1\n../480p/index.m3u8\n":                                                       false,
		"#EXTM3U\n#EXT-X-STREAM-INF:BANDWIDTH=1\nhttps://evil.example/x.m3u8\n":                                              false,
		"#EXTM3U\n#EXT-X-MEDIA:TYPE=SUBTITLES,URI=\"https://evil.example/s.m3u8\"\n#EXT-X-STREAM-INF:B=1\n480p/index.m3u8\n": false,
		"#EXTM3U\n#EXT-X-STREAM-INF:BANDWIDTH=1\nsubs/s0.m3u8\n":                                                             false, // нет файла
		"#EXTM3U\n": false,
	} {
		p := filepath.Join(dir, "master.m3u8")
		os.WriteFile(p, []byte(body), 0o640)
		if err := CheckMaster(p); (err == nil) != ok {
			t.Errorf("%q: %v", body, err)
		}
	}
}

func realTools(t *testing.T) probe.Tools {
	fp, e1 := exec.LookPath("ffprobe")
	fm, e2 := exec.LookPath("ffmpeg")
	if e1 != nil || e2 != nil {
		if os.Getenv("REQUIRE_FFMPEG") == "1" {
			t.Fatal("нет ffmpeg")
		}
		t.Skip("нет ffmpeg/ffprobe")
	}
	return probe.Tools{FFprobe: fp, FFmpeg: fm}
}

// freq — оценка частоты тона дорожки по переходам через ноль (моно 8 кГц).
func freq(t *testing.T, tl probe.Tools, playlist string) float64 {
	out, err := exec.Command(tl.FFmpeg, "-v", "error", "-i", playlist, "-ac", "1", "-ar", "8000", "-f", "s16le", "-").Output()
	if err != nil || len(out) < 16000 {
		t.Fatalf("декодирование %s: %v (%d байт)", playlist, err, len(out))
	}
	n := len(out) / 2
	z, prev := 0, int16(0)
	for i := range n {
		v := int16(binary.LittleEndian.Uint16(out[2*i:]))
		if (prev < 0) != (v < 0) {
			z++
		}
		prev = v
	}
	return float64(z) / 2 / (float64(n) / 8000)
}

// TestBuildTracksReal — синтетический mkv: два тона (440/880 Гц, jpn/rus, недоверенный title), два SRT,
// реальный ffmpeg → альтернативная аудиогруппа, субтитры WebVTT, проверенный master.
func TestBuildTracksReal(t *testing.T) {
	tl := realTools(t)
	dir := t.TempDir()
	en := filepath.Join(dir, "en.srt")
	ru := filepath.Join(dir, "ru.srt")
	os.WriteFile(en, []byte("1\n00:00:00,500 --> 00:00:02,000\n<b>Hello</b> & <script>x</script>\n\n2\n00:00:02,500 --> 00:00:03,500\nBye\n"), 0o600)
	os.WriteFile(ru, []byte("1\n00:00:01,000 --> 00:00:03,000\nПривет, мир\n"), 0o600)
	src := filepath.Join(dir, "src.mkv")
	cmd := exec.Command(tl.FFmpeg, "-v", "error", "-y", "-f", "lavfi", "-i", "testsrc2=size=640x480:rate=25:duration=4",
		"-f", "lavfi", "-i", "sine=frequency=440:duration=4", "-f", "lavfi", "-i", "sine=frequency=880:duration=4", "-i", en, "-i", ru,
		"-map", "0", "-map", "1", "-map", "2", "-map", "3", "-map", "4", "-c:v", "mpeg4", "-c:a", "aac", "-c:s", "srt",
		"-metadata:s:a:0", "language=jpn", "-metadata:s:a:1", "language=rus", "-metadata:s:a:1", `title=Evil" ,URI="../../x`,
		"-metadata:s:s:0", "language=eng", "-metadata:s:s:1", "language=rus", "-disposition:a:0", "default", "-disposition:a:1", "0", src)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("фикстура: %v %s", err, out)
	}
	ctx := context.Background()
	sum, err := tl.Check(ctx, src, mediasrc.Matroska)
	if err != nil {
		t.Fatal(err)
	}
	if len(sum.Audio) != 2 || sum.Audio[0].Lang != "ja" || !sum.Audio[0].Default || sum.Audio[1].Lang != "ru" || len(sum.Subtitles) != 2 {
		t.Fatalf("probe: %+v", sum)
	}
	st := &Store{Dir: t.TempDir()}
	r, err := st.Build(ctx, tl, src, sum, 2)
	if err != nil {
		t.Fatal(err)
	}
	if r.Audio != 2 || r.Subtitles != 2 || strings.Join(r.Profiles, ",") != "480p" {
		t.Fatalf("%+v", r)
	}
	root := filepath.Join(st.Dir, r.Key)
	m, _ := os.ReadFile(filepath.Join(root, "master.m3u8"))
	ms := string(m)
	for _, w := range []string{`TYPE=AUDIO,GROUP-ID="group_aud",NAME="Японский",DEFAULT=YES,LANGUAGE="ja"`, `NAME="Русский"`, `URI="a1/index.m3u8"`,
		`#EXT-X-MEDIA:TYPE=SUBTITLES,GROUP-ID="subs",NAME="Английский",LANGUAGE="en",DEFAULT=NO,AUTOSELECT=NO,FORCED=NO,URI="subs/s0.m3u8"`,
		`NAME="Русский",LANGUAGE="ru",DEFAULT=NO`, `AUDIO="group_aud"`, `SUBTITLES="subs"`} {
		if !strings.Contains(ms, w) {
			t.Errorf("нет %q в master:\n%s", w, ms)
		}
	}
	if strings.Contains(ms, "Evil") || strings.Contains(ms, "..") {
		t.Fatalf("недоверенный title в master:\n%s", ms)
	}
	if err := CheckMaster(filepath.Join(root, "master.m3u8")); err != nil {
		t.Fatal(err)
	}
	// Все файлы каталога — из белого списка выдачи.
	filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
		if rel, _ := filepath.Rel(root, p); !d.IsDir() && !FileRe.MatchString(filepath.ToSlash(rel)) {
			t.Errorf("файл вне FileRe: %s", rel)
		}
		return nil
	})
	f0, f1 := freq(t, tl, filepath.Join(root, "a0", "index.m3u8")), freq(t, tl, filepath.Join(root, "a1", "index.m3u8"))
	if f0 < 400 || f0 > 480 || f1 < 820 || f1 > 940 {
		t.Fatalf("тоны дорожек: %.0f / %.0f Гц", f0, f1)
	}
	v0, _ := os.ReadFile(filepath.Join(root, "subs", "s0.vtt"))
	if !strings.HasPrefix(string(v0), "WEBVTT\n") || !strings.Contains(string(v0), "Hello &amp; x") || strings.Contains(string(v0), "<") ||
		!strings.Contains(string(v0), "00:02.5") {
		t.Fatalf("s0.vtt: %q", v0)
	}
	v1, _ := os.ReadFile(filepath.Join(root, "subs", "s1.vtt"))
	if !strings.Contains(string(v1), "Привет, мир") {
		t.Fatalf("s1.vtt: %q", v1)
	}
	if out, err := exec.Command(tl.FFprobe, "-v", "error", "-show_entries", "stream=codec_type", "-of", "csv=p=0", filepath.Join(root, "480p", "index.m3u8")).Output(); err != nil || strings.Contains(string(out), "audio") {
		t.Fatalf("видео-профиль без звука: %q %v", out, err)
	}
}

// TestBuildSingleAudioCompat — одна дорожка без субтитров: прежняя раскладка, master без групп.
func TestBuildSingleAudioCompat(t *testing.T) {
	tl := realTools(t)
	dir := t.TempDir()
	src := filepath.Join(dir, "one.mp4")
	if out, err := exec.Command(tl.FFmpeg, "-v", "error", "-y", "-f", "lavfi", "-i", "testsrc2=size=320x240:rate=25:duration=3",
		"-f", "lavfi", "-i", "sine=frequency=440:duration=3", "-c:v", "mpeg4", "-c:a", "aac", "-shortest", src).CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	ctx := context.Background()
	sum, err := tl.Check(ctx, src, mediasrc.MP4)
	if err != nil {
		t.Fatal(err)
	}
	st := &Store{Dir: t.TempDir()}
	r, err := st.Build(ctx, tl, src, sum, 1)
	if err != nil || r.Audio != 0 || r.Subtitles != 0 {
		t.Fatalf("%+v %v", r, err)
	}
	m, _ := os.ReadFile(filepath.Join(st.Dir, r.Key, "master.m3u8"))
	if strings.Contains(string(m), "EXT-X-MEDIA") || strings.Contains(string(m), "SUBTITLES") {
		t.Fatalf("master изменился: %s", m)
	}
	for _, p := range []string{"a0", "subs"} {
		if _, err := os.Stat(filepath.Join(st.Dir, r.Key, p)); err == nil {
			t.Errorf("лишний каталог %s", p)
		}
	}
	if f := freq(t, tl, filepath.Join(st.Dir, r.Key, "480p", "index.m3u8")); f < 400 || f > 480 {
		t.Fatalf("звук в профиле: %.0f", f)
	}
}
