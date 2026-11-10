package server

import (
	"encoding/xml"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSecurityHeadersEverywhere(t *testing.T) {
	for _, p := range []string{"/", "/catalog", "/anime/no-such", "/age", "/robots.txt", "/livez"} {
		rec := req(t, deps(), http.MethodGet, p)
		h := rec.Header()
		for k, want := range map[string]string{
			"Content-Security-Policy": CSP, "Permissions-Policy": PermissionsPolicy,
			"X-Content-Type-Options": "nosniff", "X-Frame-Options": "DENY",
			"Cross-Origin-Opener-Policy": "same-origin", "Referrer-Policy": "strict-origin-when-cross-origin",
		} {
			if h.Get(k) != want {
				t.Errorf("%s: %s = %q", p, k, h.Get(k))
			}
		}
		if h.Get("Strict-Transport-Security") != "" {
			t.Errorf("%s: HSTS по HTTP без флага", p)
		}
	}
	for _, bad := range []string{"unsafe-inline", "unsafe-eval", "*"} {
		if strings.Contains(CSP, bad) {
			t.Errorf("CSP содержит %q", bad)
		}
	}
	// Отказ без подтверждения возраста тоже несёт заголовки.
	r := httptest.NewRecorder()
	New(deps()).ServeHTTP(r, httptest.NewRequest(http.MethodGet, "/", nil))
	if r.Header().Get("Content-Security-Policy") == "" {
		t.Error("303 age gate без CSP")
	}
	// Страница ошибки 413 (тело больше BodyLimit) — тоже с заголовками.
	d := deps()
	d.BodyLimit = "1K"
	big := httptest.NewRequest(http.MethodPost, "/age", strings.NewReader(strings.Repeat("a", 5000)))
	big.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	r = httptest.NewRecorder()
	New(d).ServeHTTP(r, big)
	if r.Code != http.StatusRequestEntityTooLarge || r.Header().Get("Content-Security-Policy") != CSP || r.Header().Get("X-Frame-Options") != "DENY" {
		t.Errorf("413: %d CSP=%q XFO=%q", r.Code, r.Header().Get("Content-Security-Policy"), r.Header().Get("X-Frame-Options"))
	}
}

func TestHSTSOnlyBehindHTTPS(t *testing.T) {
	d := deps()
	d.HSTS = true
	plain := httptest.NewRecorder()
	New(d).ServeHTTP(plain, Adult(httptest.NewRequest(http.MethodGet, "/", nil)))
	if plain.Header().Get("Strict-Transport-Security") != "" {
		t.Fatal("HSTS по HTTP")
	}
	r := Adult(httptest.NewRequest(http.MethodGet, "/", nil))
	r.Header.Set("X-Forwarded-Proto", "https")
	tls := httptest.NewRecorder()
	New(d).ServeHTTP(tls, r)
	if !strings.HasPrefix(tls.Header().Get("Strict-Transport-Security"), "max-age=31536000") {
		t.Fatal("нет HSTS за HTTPS-прокси")
	}
	r2 := httptest.NewRequest(http.MethodGet, "/", nil)
	r2.Header.Set("X-Forwarded-Proto", "https")
	off := httptest.NewRecorder()
	New(deps()).ServeHTTP(off, r2)
	if off.Header().Get("Strict-Transport-Security") != "" {
		t.Fatal("HSTS при выключенном флаге")
	}
}

func TestRobotsWithoutAgeCookie(t *testing.T) {
	d := deps()
	d.BaseURL = "https://example.org"
	rec := httptest.NewRecorder()
	New(d).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/robots.txt", nil))
	b := rec.Body.String()
	if rec.Code != 200 || !strings.HasPrefix(rec.Header().Get("Content-Type"), "text/plain") {
		t.Fatalf("%d %s", rec.Code, rec.Header().Get("Content-Type"))
	}
	for _, w := range []string{"User-agent: *", "Allow: /help$", "Allow: /privacy$", "Allow: /terms$", "Disallow: /\n", "Sitemap: https://example.org/sitemap.xml"} {
		if !strings.Contains(b, w) {
			t.Errorf("robots.txt без %q", w)
		}
	}
	if strings.Contains(b, "Allow: /catalog") || strings.Contains(b, "Allow: /anime") {
		t.Error("каталог разрешён к индексации")
	}
}

func TestSitemapOnlyLegalPages(t *testing.T) {
	d := deps()
	d.BaseURL = "https://example.org"
	rec := httptest.NewRecorder()
	New(d).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/sitemap.xml", nil))
	if rec.Code != 200 {
		t.Fatalf("%d", rec.Code)
	}
	var s struct {
		URLs []struct {
			Loc string `xml:"loc"`
		} `xml:"url"`
	}
	if err := xml.Unmarshal(rec.Body.Bytes(), &s); err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, u := range s.URLs {
		got = append(got, u.Loc)
	}
	if strings.Join(got, ",") != "https://example.org/help,https://example.org/privacy,https://example.org/terms" {
		t.Fatalf("sitemap: %v", got)
	}
}

func TestMetaRobots(t *testing.T) {
	if b := req(t, deps(), http.MethodGet, "/catalog").Body.String(); !strings.Contains(b, `content="noindex, nofollow"`) {
		t.Error("каталог без noindex")
	}
	if b := req(t, deps(), http.MethodGet, "/help").Body.String(); strings.Contains(b, "noindex") {
		t.Error("/help закрыт от индексации")
	}
}

// TestPermissionsPolicyNoCohortDirectives — устаревшие interest-cohort/browsing-topics не отправляются
// (браузеры пишут предупреждения о нераспознанных директивах).
func TestPermissionsPolicyNoCohortDirectives(t *testing.T) {
	for _, d := range []string{"interest-cohort", "browsing-topics"} {
		if strings.Contains(PermissionsPolicy, d) {
			t.Errorf("Permissions-Policy содержит %s", d)
		}
	}
}

// Статика с хешем версии (?v=…, ссылка из layout) кэшируется на год, без версии — с ревалидацией.
func TestStaticCacheControl(t *testing.T) {
	d := Deps{StaticDir: t.TempDir()}
	if err := os.WriteFile(filepath.Join(d.StaticDir, "app.css"), []byte("body{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	for path, want := range map[string]string{
		"/static/app.css?v=abc123": "public, max-age=31536000, immutable",
		"/static/app.css":          "public, max-age=300, must-revalidate",
	} {
		if got := req(t, d, http.MethodGet, path).Header().Get("Cache-Control"); got != want {
			t.Errorf("%s: Cache-Control %q, ждали %q", path, got, want)
		}
	}
}
