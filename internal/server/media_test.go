package server

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

var posterBytes = []byte("RIFF\x00\x00\x00\x00WEBPVP8 fake-poster")

func posterDeps(t *testing.T) (Deps, string) {
	t.Helper()
	root := t.TempDir()
	dir := filepath.Join(root, "posters")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	must := func(err error) {
		if err != nil {
			t.Fatal(err)
		}
	}
	must(os.WriteFile(filepath.Join(dir, "frieren.webp"), posterBytes, 0o644))
	must(os.WriteFile(filepath.Join(dir, "notes.txt"), []byte("secret"), 0o644))
	must(os.WriteFile(filepath.Join(dir, "evil.html"), []byte("<script>"), 0o644))
	must(os.WriteFile(filepath.Join(root, "outside.webp"), []byte("outside"), 0o644))
	must(os.Symlink(filepath.Join(root, "outside.webp"), filepath.Join(dir, "link-out.webp")))
	must(os.Mkdir(filepath.Join(dir, "sub.webp"), 0o755))
	d := deps()
	d.PostersDir = dir
	return d, dir
}

func mediaGet(d Deps, target string, adult bool, hdr map[string]string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(http.MethodGet, target, nil)
	for k, v := range hdr {
		r.Header.Set(k, v)
	}
	if adult {
		r = Adult(r)
	}
	rec := httptest.NewRecorder()
	New(d).ServeHTTP(rec, r)
	return rec
}

func TestPosterAgeGate(t *testing.T) {
	d, _ := posterDeps(t)
	for _, c := range []struct {
		name string
		hdr  map[string]string
		code int
	}{
		{"img из страницы", map[string]string{"Sec-Fetch-Dest": "image", "Accept": "image/avif,image/webp,*/*"}, 403},
		{"curl без заголовков", nil, 403},
		{"Accept image без Sec-Fetch", map[string]string{"Accept": "image/webp"}, 403},
		{"fetch с Accept text/html, но dest=image", map[string]string{"Sec-Fetch-Dest": "image", "Accept": "text/html"}, 403},
		{"переход в браузере", map[string]string{"Sec-Fetch-Dest": "document", "Accept": "text/html"}, 303},
		{"переход без Sec-Fetch", map[string]string{"Accept": "text/html,*/*"}, 303},
	} {
		rec := mediaGet(d, "/media/posters/frieren.webp", false, c.hdr)
		if rec.Code != c.code || bytes.Contains(rec.Body.Bytes(), posterBytes) {
			t.Errorf("%s: код %d, want %d", c.name, rec.Code, c.code)
		}
		if c.code == 303 && !strings.HasPrefix(rec.Header().Get("Location"), "/age?next=%2Fmedia%2Fposters%2Ffrieren.webp") {
			t.Errorf("%s: Location %q", c.name, rec.Header().Get("Location"))
		}
		if rec.Header().Get("Cache-Control") != "no-store" || !strings.Contains(strings.Join(rec.Header().Values("Vary"), ","), "Cookie") {
			t.Errorf("%s: заголовки отказа %v", c.name, rec.Header())
		}
	}
}

func TestPosterServed(t *testing.T) {
	d, _ := posterDeps(t)
	rec := mediaGet(d, "/media/posters/frieren.webp", true, map[string]string{"Sec-Fetch-Dest": "image"})
	h := rec.Header()
	if rec.Code != 200 || !bytes.Equal(rec.Body.Bytes(), posterBytes) {
		t.Fatalf("код %d, тело %q", rec.Code, rec.Body.String())
	}
	for k, want := range map[string]string{"Content-Type": "image/webp", "X-Content-Type-Options": "nosniff", "Cache-Control": "private, max-age=86400", "Vary": "Cookie", "Accept-Ranges": "bytes"} {
		if !strings.Contains(strings.Join(h.Values(k), ","), want) {
			t.Errorf("%s = %q, want %q", k, h.Values(k), want)
		}
	}
	lm := h.Get("Last-Modified")
	if lm == "" {
		t.Fatal("нет Last-Modified")
	}
	if rec := mediaGet(d, "/media/posters/frieren.webp", true, map[string]string{"If-Modified-Since": lm}); rec.Code != 304 {
		t.Errorf("If-Modified-Since: %d", rec.Code)
	}
	if rec := mediaGet(d, "/media/posters/frieren.webp", true, map[string]string{"Range": "bytes=0-3"}); rec.Code != 206 || rec.Body.String() != "RIFF" {
		t.Errorf("Range: %d %q", rec.Code, rec.Body.String())
	}
	if rec := mediaGet(d, "/media/posters/frieren.webp", true, nil); rec.Code != 200 {
		t.Errorf("HEAD/без заголовков: %d", rec.Code)
	}
}

func TestPosterPathAttacks(t *testing.T) {
	d, _ := posterDeps(t)
	for _, p := range []string{
		"/media/posters/../posters/frieren.webp",
		"/media/posters/..%2Foutside.webp",
		"/media/posters/%2e%2e/outside.webp",
		"/media/posters/%2e%2e%2foutside.webp",
		"/media/posters/frieren%2ewebp",
		"/media/posters//etc/passwd",
		"/media/posters/%2Fetc%2Fpasswd",
		"/media/posters/sub/frieren.webp",
		"/media/posters/link-out.webp", // симлинк за пределы корня
		"/media/posters/sub.webp",      // каталог
		"/media/posters/notes.txt",     // не картинка
		"/media/posters/evil.html",
		"/media/posters/frieren.WEBP",
		"/media/posters/.hidden.webp",
		"/media/posters/no-such.webp",
		"/media/posters/",
		"/media/other.webp",
	} {
		rec := mediaGet(d, p, true, nil)
		if rec.Code != 404 && rec.Code != 400 {
			t.Errorf("%s: код %d", p, rec.Code)
		}
		if b := rec.Body.String(); strings.Contains(b, "outside") || strings.Contains(b, "secret") || strings.Contains(b, "<script>") {
			t.Errorf("%s: утечка содержимого", p)
		}
	}
	// без каталога постеров — 404
	d.PostersDir = ""
	if rec := mediaGet(d, "/media/posters/frieren.webp", true, nil); rec.Code != 404 {
		t.Errorf("без каталога: %d", rec.Code)
	}
}
