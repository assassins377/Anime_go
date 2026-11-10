package server

import (
	"context"
	"crypto/sha512"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"goanime/internal/manage"
	"goanime/web/view"
)

const testHLSKey = "0123456789abcdef0123456789abcdef"

// fakePlayback: эпизод 1 — опубликован и готов (права WW); 2 — опубликован, HLS нет;
// 3 — готов, права только на JP (ADR 0022); прочие — нет/скрыт.
type fakePlayback struct{}

func (fakePlayback) PlayableHLS(_ context.Context, id int64, country string) (string, error) {
	if id == 1 || (id == 3 && country == "JP") {
		return testHLSKey, nil
	}
	return "", manage.ErrNotFound
}

func hlsDir(t *testing.T) *os.Root {
	t.Helper()
	d := t.TempDir()
	files := map[string]string{
		"master.m3u8":        "#EXTM3U\n#EXT-X-STREAM-INF:BANDWIDTH=1000000,RESOLUTION=854x480\n480p/index.m3u8\n",
		"480p/index.m3u8":    "#EXTM3U\n#EXT-X-MAP:URI=\"init_0.mp4\"\n#EXTINF:6,\nseg_00000.m4s\n#EXT-X-ENDLIST\n",
		"480p/init_0.mp4":    "init",
		"480p/seg_00000.m4s": "0123456789",
		"480p/notes.txt":     "secret",
		"a1/index.m3u8":      "#EXTM3U\n#EXT-X-MAP:URI=\"init_3.mp4\"\n#EXTINF:6,\nseg_00000.m4s\n#EXT-X-ENDLIST\n",
		"a1/init_3.mp4":      "ainit",
		"a1/seg_00000.m4s":   "audio",
		"subs/s0.m3u8":       "#EXTM3U\n#EXTINF:6,\ns0.vtt\n#EXT-X-ENDLIST\n",
		"subs/s0.vtt":        "WEBVTT\n\n00:01.000 --> 00:02.000\nПривет\n",
		"subs/raw.vtt":       "secret",
	}
	for n, b := range files {
		p := filepath.Join(d, testHLSKey, n)
		_ = os.MkdirAll(filepath.Dir(p), 0o750)
		if err := os.WriteFile(p, []byte(b), 0o640); err != nil {
			t.Fatal(err)
		}
	}
	_ = os.WriteFile(filepath.Join(d, "outside.m4s"), []byte("x"), 0o640)
	_ = os.Symlink(filepath.Join(d, "outside.m4s"), filepath.Join(d, testHLSKey, "480p", "seg_00009.m4s"))
	r, err := os.OpenRoot(d)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { r.Close() })
	return r
}

func playbackClient(t *testing.T, off bool) *adminClient {
	t.Helper()
	root := hlsDir(t)
	c, fa := newAdminClientWith(t, true, func(d *Deps) {
		d.Playback, d.HLS, d.PlaybackOff = fakePlayback{}, root, off
	})
	fa.hasTOTP = true
	return c
}

func login(t *testing.T, c *adminClient) {
	t.Helper()
	c.login("owner", "correct horse battery", nil)
	v := c.get("/admin/totp")
	if r := c.post("/admin/totp", url.Values{"_csrf": {csrfFrom(t, v.Body.String())}, "code": {"123456"}}, nil); r.Code != http.StatusSeeOther {
		t.Fatalf("второй фактор: %d", r.Code)
	}
}

// TestHLSAccessMatrix — проверка на каждом запросе (ADR 0013): гость, без возраста, скрытый/неготовый,
// неверные пути, HEAD, Range, типы, заголовки кэша; выход из сессии сразу закрывает доступ.
func TestHLSAccessMatrix(t *testing.T) {
	c := playbackClient(t, false)
	files := []string{"master.m3u8", "480p/index.m3u8", "480p/init_0.mp4", "480p/seg_00000.m4s", "a1/index.m3u8", "a1/init_3.mp4", "a1/seg_00000.m4s", "subs/s0.m3u8", "subs/s0.vtt"}

	// Гость (нет сессии): 403 на любой файл, тело не отдаётся.
	for _, f := range files {
		if r := c.get("/media/hls/1/" + f); r.Code != http.StatusForbidden || strings.Contains(r.Body.String(), "EXTM3U") {
			t.Fatalf("гость %s: %d", f, r.Code)
		}
	}
	// Сессия без второго фактора — тоже гость.
	c.login("owner", "correct horse battery", nil)
	if r := c.get("/media/hls/1/master.m3u8"); r.Code != http.StatusForbidden {
		t.Fatalf("без TOTP: %d", r.Code)
	}
	v := c.get("/admin/totp")
	if r := c.post("/admin/totp", url.Values{"_csrf": {csrfFrom(t, v.Body.String())}, "code": {"123456"}}, nil); r.Code != http.StatusSeeOther {
		t.Fatalf("второй фактор: %d", r.Code)
	}

	types := map[string]string{".m3u8": "application/vnd.apple.mpegurl", ".mp4": "video/mp4", ".m4s": "video/iso.segment", ".vtt": "text/vtt; charset=utf-8"}
	for _, f := range files {
		r := c.get("/media/hls/1/" + f)
		if r.Code != 200 || r.Header().Get("Content-Type") != types[filepath.Ext(f)] || r.Header().Get("Cache-Control") != "private, no-store" ||
			r.Header().Get("X-Content-Type-Options") != "nosniff" || !strings.Contains(r.Header().Get("Vary"), "Cookie") {
			t.Fatalf("%s: %d %v", f, r.Code, r.Header())
		}
	}
	// Range и HEAD — та же проверка.
	rq := httptest.NewRequest(http.MethodGet, "/media/hls/1/480p/seg_00000.m4s", nil)
	rq.Header.Set("Range", "bytes=2-5")
	if r := c.do(rq); r.Code != http.StatusPartialContent || r.Body.String() != "2345" || r.Header().Get("Content-Range") != "bytes 2-5/10" {
		t.Fatalf("Range: %d %q %s", r.Code, r.Body.String(), r.Header().Get("Content-Range"))
	}
	rq = httptest.NewRequest(http.MethodGet, "/media/hls/1/480p/seg_00000.m4s", nil)
	rq.Header.Set("Range", "bytes=50-60")
	if r := c.do(rq); r.Code != http.StatusRequestedRangeNotSatisfiable {
		t.Fatalf("Range за концом: %d", r.Code)
	}
	rq = httptest.NewRequest(http.MethodGet, "/media/hls/1/subs/s0.vtt", nil)
	rq.Header.Set("Range", "bytes=0-5")
	if r := c.do(rq); r.Code != http.StatusPartialContent || r.Body.String() != "WEBVTT" {
		t.Fatalf("Range субтитров: %d %q", r.Code, r.Body.String())
	}
	if r := c.do(httptest.NewRequest(http.MethodHead, "/media/hls/1/a1/seg_00000.m4s", nil)); r.Code != 200 || r.Body.Len() != 0 {
		t.Fatalf("HEAD аудио: %d", r.Code)
	}
	if r := c.do(httptest.NewRequest(http.MethodHead, "/media/hls/1/480p/seg_00000.m4s", nil)); r.Code != 200 || r.Body.Len() != 0 || r.Header().Get("Content-Length") != "10" {
		t.Fatalf("HEAD: %d %d %s", r.Code, r.Body.Len(), r.Header().Get("Content-Length"))
	}

	// Скрытый/несуществующий/неготовый эпизод и неверные пути — одинаковый 404.
	for _, p := range []string{"/media/hls/2/master.m3u8", "/media/hls/99/master.m3u8", "/media/hls/01/master.m3u8", "/media/hls/x/master.m3u8",
		"/media/hls/0/master.m3u8", "/media/hls/1/480p/notes.txt", "/media/hls/1/480p/seg_00009.m4s", "/media/hls/1/../" + testHLSKey + "/master.m3u8",
		"/media/hls/1/480p/../master.m3u8", "/media/hls/1/%2e%2e/master.m3u8", "/media/hls/1/480p%2Findex.m3u8", "/media/hls/1/" + testHLSKey + "/master.m3u8",
		"/media/hls/1/1080p/index.m3u8", "/media/hls/1/", "/media/hls/1/.master.m3u8",
		"/media/hls/1/subs/raw.vtt", "/media/hls/1/subs/s4.vtt", "/media/hls/1/subs/s1.vtt", "/media/hls/1/subs/../master.m3u8", "/media/hls/1/subs%2Fs0.vtt",
		"/media/hls/1/a9/index.m3u8", "/media/hls/1/a1/../../" + testHLSKey + "/a1/index.m3u8", "/media/hls/1/a1/init_33.mp4", "/media/hls/1/subs/s0.srt"} {
		if r := c.get(p); r.Code != http.StatusNotFound {
			t.Errorf("%s: %d", p, r.Code)
		}
	}

	// Без подтверждения возраста: ресурс — 403 (ageGate), даже с сессией.
	rq = httptest.NewRequest(http.MethodGet, "/media/hls/1/master.m3u8", nil)
	for _, ck := range c.cookies {
		rq.AddCookie(ck)
	}
	rec := httptest.NewRecorder()
	c.h.ServeHTTP(rec, rq)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("без возраста: %d", rec.Code)
	}

	// Выход — доступ закрыт на следующем же запросе.
	ep := c.get("/admin").Body.String()
	if r := c.post("/logout", url.Values{"_csrf": {csrfFrom(t, ep)}}, nil); r.Code != http.StatusSeeOther {
		t.Fatalf("выход: %d", r.Code)
	}
	for _, f := range files {
		if r := c.get("/media/hls/1/" + f); r.Code != http.StatusForbidden {
			t.Fatalf("после выхода %s: %d", f, r.Code)
		}
	}
}

// TestPlaybackKillSwitch — APP_PLAYBACK=false: ресурсы 404, плеера нет.
func TestPlaybackKillSwitch(t *testing.T) {
	c := playbackClient(t, true)
	login(t, c)
	if r := c.get("/media/hls/1/master.m3u8"); r.Code != http.StatusNotFound {
		t.Fatalf("выключатель: %d", r.Code)
	}
	b := c.get("/anime/lantern/episodes/1").Body.String()
	if strings.Contains(b, "<video") || !strings.Contains(b, "Просмотр временно выключен.") {
		t.Fatalf("страница при выключателе:\n%s", b)
	}
}

// TestEpisodePlayer — состояния плеера на странице серии, скрипты, CSP, без автоперехода.
func TestEpisodePlayer(t *testing.T) {
	c := playbackClient(t, false)
	b := c.get("/anime/lantern/episodes/1").Body.String()
	if strings.Contains(b, "<video") || strings.Contains(b, "/media/hls/") || !strings.Contains(b, "только приглашённым тестировщикам") {
		t.Fatalf("гость:\n%s", b)
	}
	login(t, c)
	r := c.get("/anime/lantern/episodes/1")
	b = r.Body.String()
	for _, w := range []string{`data-src="/media/hls/1/master.m3u8"`, `<video controls playsinline preload="metadata"`, `id="player-q"`,
		`src="` + view.HLSJS + `" integrity="` + view.HLSJSIntegrity + `"`, `/static/player.js`, "Для просмотра нужен JavaScript.", `rel="next"`} {
		if !strings.Contains(b, w) {
			t.Errorf("нет %q", w)
		}
	}
	if strings.Contains(b, "autoplay") || r.Header().Get("Cache-Control") != "private, no-store" {
		t.Errorf("autoplay или кэш: %s", r.Header().Get("Cache-Control"))
	}
	csp := r.Header().Get("Content-Security-Policy")
	for _, w := range []string{"script-src 'self';", "media-src 'self' blob:;", "worker-src 'self' blob:;", "connect-src 'self';"} {
		if !strings.Contains(csp, w) {
			t.Errorf("CSP без %q: %s", w, csp)
		}
	}
	if strings.Contains(csp, "unsafe") || strings.Contains(csp, "http") {
		t.Errorf("CSP шире нужного: %s", csp)
	}
	if b := c.get("/anime/lantern/episodes/2").Body.String(); strings.Contains(b, "<video") || !strings.Contains(b, "сейчас недоступно") {
		t.Fatalf("не готов:\n%s", b)
	}
	// Без APP_ADMIN блока плеера нет вовсе.
	if b := req(t, deps(), http.MethodGet, "/anime/lantern/episodes/1").Body.String(); strings.Contains(b, "player") {
		t.Fatal("плеер без APP_ADMIN")
	}
}

// TestVendoredHLSJS — своя копия hls.js совпадает с SRI в шаблоне; в скрипте плеера нет автоперехода.
func TestVendoredHLSJS(t *testing.T) {
	b, err := os.ReadFile("../../web" + strings.TrimPrefix(view.HLSJS, ""))
	if err != nil {
		t.Fatal(err)
	}
	sum := sha512.Sum384(b)
	if got := "sha384-" + base64.StdEncoding.EncodeToString(sum[:]); got != view.HLSJSIntegrity {
		t.Fatalf("SRI %s != %s", got, view.HLSJSIntegrity)
	}
	js, err := os.ReadFile("../../web/static/player.js")
	if err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"'ended'", "autoplay", ".play(", "innerHTML", "location.search", "http://", "https://"} {
		if strings.Contains(string(js), bad) {
			t.Errorf("player.js содержит %q", bad)
		}
	}
}
