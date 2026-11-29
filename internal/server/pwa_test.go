package server

import (
	"image"
	_ "image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/labstack/echo/v5"

	"goanime/internal/flags"
)

var pwaOnFlags = flags.File{CurrentLevel: "L1", Flags: map[string]flags.Flag{"pwa": {Level: "L3", Default: true}}}

func pwaDeps() Deps {
	return Deps{Flags: pwaOnFlags, Pages: fakePages{}, Catalog: fakeCatalog{total: 1}, StaticDir: "../../web/static"}
}

func TestPWAFlagOffNoRoutes(t *testing.T) {
	d := Deps{StaticDir: "../../web/static"}
	for _, p := range []string{"/sw.js", "/manifest.webmanifest", "/offline"} {
		if c := req(t, d, http.MethodGet, p).Code; c != http.StatusNotFound {
			t.Errorf("%s: %d, ждали 404", p, c)
		}
	}
	b := req(t, d, http.MethodGet, "/catalog").Body.String()
	if strings.Contains(b, "manifest.webmanifest") || strings.Contains(b, "pwa.js") || strings.Contains(b, "beforeinstallprompt") {
		t.Error("без флага pwa в разметке не должно быть манифеста, pwa.js и beforeinstallprompt")
	}
}

func TestPWARoutesAndHeaders(t *testing.T) {
	d := pwaDeps()
	// Вне age gate: без cookie не 303.
	for _, p := range []string{"/sw.js", "/manifest.webmanifest", "/offline"} {
		rec := httptest.NewRecorder()
		New(d).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, p, nil))
		if rec.Code != http.StatusOK {
			t.Errorf("%s без age cookie: %d", p, rec.Code)
		}
		if rec.Header().Get("X-Robots-Tag") != "noindex" {
			t.Errorf("%s: нет X-Robots-Tag noindex", p)
		}
		if rec.Header().Get("Content-Security-Policy") != CSP {
			t.Errorf("%s: нет CSP", p)
		}
	}
	sw := req(t, d, http.MethodGet, "/sw.js")
	if ct := sw.Header().Get("Content-Type"); !strings.Contains(ct, "javascript") {
		t.Errorf("/sw.js Content-Type %q", ct)
	}
	if sw.Header().Get("Cache-Control") != "max-age=0, must-revalidate" {
		t.Errorf("/sw.js Cache-Control %q", sw.Header().Get("Cache-Control"))
	}
	body := sw.Body.String()
	if strings.Contains(body, "__CACHE_VERSION__") || strings.Contains(body, "__PRECACHE__") {
		t.Error("в /sw.js остались плейсхолдеры")
	}
	for _, deny := range []string{"/admin", "/account", "/login", "/media/", "/u", "/views/", "/age", "/lang"} {
		if !strings.Contains(body, deny) {
			t.Errorf("в SW нет запрета %q", deny)
		}
	}
	if !strings.Contains(body, "age_ok=v2") || !strings.Contains(body, "v1") {
		t.Error("SW должен принимать подписанную cookie v2 и отвергать неподписанное v1")
	}
	if strings.Contains(body, "beforeinstallprompt") {
		t.Error("SW не должен использовать beforeinstallprompt")
	}

	man := req(t, d, http.MethodGet, "/manifest.webmanifest")
	if ct := man.Header().Get("Content-Type"); !strings.Contains(ct, "manifest") {
		t.Errorf("manifest Content-Type %q", ct)
	}
	mb := man.Body.String()
	for _, w := range []string{`"name":"Hentaiplus"`, `"start_url":"/"`, `"display":"standalone"`, `"theme_color":"#111111"`, `"background_color":"#ffffff"`, `"lang":"ru"`, "icon-192.png", "icon-512.png", "maskable", "apple-touch-icon"} {
		if w == "apple-touch-icon" {
			continue // apple-touch — в HTML, не обязательно в манифесте
		}
		if !strings.Contains(mb, w) {
			t.Errorf("манифест без %s", w)
		}
	}

	off := req(t, d, http.MethodGet, "/offline")
	b := off.Body.String()
	if !strings.Contains(b, "Нет сети") || !strings.Contains(b, `content="noindex, nofollow"`) {
		t.Error("/offline: нет заголовка «Нет сети» или noindex")
	}
	if !strings.Contains(b, `name="viewport"`) || !strings.Contains(b, `rel="icon"`) {
		t.Error("/offline: нет viewport или favicon")
	}
	if off.Header().Get("Cache-Control") != "public, max-age=300, must-revalidate" {
		t.Errorf("/offline Cache-Control %q", off.Header().Get("Cache-Control"))
	}
	en := req(t, d, http.MethodGet, "/offline?hl=en")
	if !strings.Contains(en.Body.String(), "You&#39;re offline") && !strings.Contains(en.Body.String(), "You're offline") {
		t.Errorf("/offline?hl=en: нет английского заголовка: %s", en.Body.String()[:min(400, en.Body.Len())])
	}
}

func pwaI18nFlags() flags.File {
	return flags.File{CurrentLevel: "L1", Flags: map[string]flags.Flag{
		"pwa":     {Level: "L3", Default: true},
		"i18n_en": {Level: "L4", Default: true},
	}}
}

func TestPWAManifestLangCookie(t *testing.T) {
	d := pwaDeps()
	d.Flags = pwaI18nFlags()
	rec := httptest.NewRecorder()
	r := Adult(httptest.NewRequest(http.MethodGet, "/manifest.webmanifest", nil))
	r.AddCookie(&http.Cookie{Name: "lang", Value: "en"})
	New(d).ServeHTTP(rec, r)
	if !strings.Contains(rec.Body.String(), `"lang":"en"`) {
		t.Errorf("манифест с lang=en: %s", rec.Body.String())
	}
	if !strings.Contains(rec.Header().Get("Vary"), "Cookie") {
		t.Error("манифест без Vary: Cookie")
	}
}

func TestPWALayoutLinksAndNoPrompt(t *testing.T) {
	d := pwaDeps()
	d.Flags = pwaI18nFlags()
	for _, p := range []string{"/catalog", "/age"} {
		var rec *httptest.ResponseRecorder
		if p == "/age" {
			rec = httptest.NewRecorder()
			New(d).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, p, nil))
		} else {
			rec = req(t, d, http.MethodGet, p)
		}
		b := rec.Body.String()
		for _, w := range []string{`rel="manifest"`, `href="/manifest.webmanifest"`, `rel="apple-touch-icon"`, `/static/icons/apple-touch-icon.png`, `name="theme-color"`, `content="#111111"`, "pwa.js"} {
			if !strings.Contains(b, w) {
				t.Errorf("%s: нет %q", p, w)
			}
		}
		if strings.Contains(b, "beforeinstallprompt") || strings.Contains(strings.ToLower(b), "установить приложение") {
			t.Errorf("%s: не должно быть своей кнопки/промпта установки", p)
		}
	}
	js, err := os.ReadFile("../../web/static/pwa.js")
	if err != nil {
		t.Fatal(err)
	}
	s := string(js)
	if strings.Contains(s, "beforeinstallprompt") {
		t.Error("pwa.js не должен перехватывать beforeinstallprompt")
	}
	if !strings.Contains(s, "serviceWorker") || !strings.Contains(s, "/sw.js") {
		t.Error("pwa.js должен регистрировать /sw.js")
	}
}

func TestPWAPublicCacheOnCatalogNotHomeOrEpisode(t *testing.T) {
	d := pwaDeps()
	for _, p := range []string{"/catalog", "/search?q=test", "/genres", "/years/2021", "/anime/lantern"} {
		cc := req(t, d, http.MethodGet, p).Header().Get("Cache-Control")
		if cc != pwaPublicCache {
			t.Errorf("%s: Cache-Control %q, ждали %q", p, cc, pwaPublicCache)
		}
	}
	if cc := req(t, d, http.MethodGet, "/anime/lantern/episodes/1").Header().Get("Cache-Control"); strings.Contains(cc, "public") {
		t.Errorf("страница серии не должна быть public: %q", cc)
	}
	// Без флага — не навязываем public.
	off := req(t, Deps{Pages: fakePages{}, Catalog: fakeCatalog{total: 1}}, http.MethodGet, "/catalog")
	if cc := off.Header().Get("Cache-Control"); strings.Contains(cc, "public") {
		t.Errorf("без pwa каталог не должен быть public: %q", cc)
	}
}

func TestPWADoesNotOverridePrivateCache(t *testing.T) {
	e := echo.New()
	rec := httptest.NewRecorder()
	c := e.NewContext(httptest.NewRequest(http.MethodGet, "/catalog", nil), rec)
	c.Response().Header().Set("Cache-Control", "private, no-store")
	setPWAPublicCache(c, true)
	if got := c.Response().Header().Get("Cache-Control"); got != "private, no-store" {
		t.Errorf("перезаписали Cache-Control: %q", got)
	}
}

func TestPWAIconsFromLogo(t *testing.T) {
	dir := "../../web/static/icons"
	want := map[string][2]int{
		"icon-192.png":          {192, 192},
		"icon-512.png":          {512, 512},
		"icon-192-maskable.png": {192, 192},
		"icon-512-maskable.png": {512, 512},
		"apple-touch-icon.png":  {180, 180},
	}
	for name, sz := range want {
		f, err := os.Open(filepath.Join(dir, name))
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		cfg, _, err := image.DecodeConfig(f)
		f.Close()
		if err != nil {
			t.Errorf("%s: decode: %v", name, err)
			continue
		}
		if cfg.Width != sz[0] || cfg.Height != sz[1] {
			t.Errorf("%s: %dx%d, ждали %dx%d", name, cfg.Width, cfg.Height, sz[0], sz[1])
		}
	}
}

func TestPWACSPAllowsSameOriginWorker(t *testing.T) {
	if !strings.Contains(CSP, "worker-src 'self'") || !strings.Contains(CSP, "script-src 'self'") {
		t.Error("CSP должен разрешать свой script и worker")
	}
	for _, bad := range []string{"unsafe-inline", "unsafe-eval", "cdn"} {
		if strings.Contains(CSP, bad) {
			t.Errorf("CSP содержит %q", bad)
		}
	}
}
