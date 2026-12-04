package server

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"goanime/internal/flags"
	"goanime/internal/i18n"
)

var i18nOnFlags = flags.File{CurrentLevel: "L1", Flags: map[string]flags.Flag{
	"i18n_en": {Level: "L4", Default: true, Exception: "docs/adr/0039-i18n-en-flag-exception.md", ExceptionUntil: "2027-02-11"},
}}

func reqLang(t *testing.T, d Deps, method, path, lang string) *httptest.ResponseRecorder {
	t.Helper()
	r := Adult(httptest.NewRequest(method, path, nil))
	if lang != "" {
		r.AddCookie(&http.Cookie{Name: i18n.CookieName, Value: lang})
	}
	rec := httptest.NewRecorder()
	New(d).ServeHTTP(rec, r)
	return rec
}

func TestI18nDefaultRussian(t *testing.T) {
	d := deps()
	d.Flags = i18nOnFlags
	rec := reqLang(t, d, http.MethodGet, "/", "")
	b := rec.Body.String()
	if rec.Code != 200 || !strings.Contains(b, `<html lang="ru">`) {
		t.Fatalf("default lang: %d %s", rec.Code, b[:min(400, len(b))])
	}
	if !strings.Contains(strings.Join(rec.Header().Values("Vary"), ","), "Cookie") {
		t.Errorf("нет Vary: Cookie: %v", rec.Header().Values("Vary"))
	}
	if !strings.Contains(b, "Каталог") {
		t.Error("нет русской навигации")
	}
}

func TestI18nEnglishCookie(t *testing.T) {
	d := deps()
	d.Flags = i18nOnFlags
	rec := reqLang(t, d, http.MethodGet, "/", "en")
	b := rec.Body.String()
	if rec.Code != 200 || !strings.Contains(b, `<html lang="en">`) {
		t.Fatalf("en lang: %d", rec.Code)
	}
	if strings.Contains(b, `<html lang="ru">`) {
		t.Error("остался lang=ru")
	}
	for _, w := range []string{"Catalog", "Genres", "Help", "Privacy"} {
		if !strings.Contains(b, w) {
			t.Errorf("нет %q", w)
		}
	}
	if !strings.Contains(strings.Join(rec.Header().Values("Vary"), ","), "Cookie") {
		t.Errorf("нет Vary: Cookie: %v", rec.Header().Values("Vary"))
	}
}

func TestI18nFlagOffIgnoresCookieAndHidesSwitcher(t *testing.T) {
	d := deps()
	d.Flags = flags.File{CurrentLevel: "L1"}
	rec := reqLang(t, d, http.MethodGet, "/", "en")
	b := rec.Body.String()
	if strings.Contains(b, `<html lang="en">`) || strings.Contains(b, `action="/lang"`) {
		t.Fatal("при выключенном флаге язык или переключатель видны")
	}
	if !strings.Contains(b, `<html lang="ru">`) {
		t.Fatal("ожидался lang=ru")
	}
}

func TestLangPostSetsCookieAndSafeNext(t *testing.T) {
	d := deps()
	d.Flags = i18nOnFlags
	form := url.Values{"lang": {"en"}, "next": {"/catalog?year=2020"}}
	r := Adult(httptest.NewRequest(http.MethodPost, "/lang", strings.NewReader(form.Encode())))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	r.Header.Set("Sec-Fetch-Site", "same-origin")
	rec := httptest.NewRecorder()
	New(d).ServeHTTP(rec, r)
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/catalog?year=2020" {
		t.Fatalf("redirect: %d %s", rec.Code, rec.Header().Get("Location"))
	}
	if rec.Header().Get("Cache-Control") != "no-store" || rec.Header().Get("X-Robots-Tag") != "noindex" {
		t.Errorf("заголовки /lang: %v", rec.Header())
	}
	var got *http.Cookie
	for _, ck := range rec.Result().Cookies() {
		if ck.Name == i18n.CookieName {
			got = ck
		}
	}
	if got == nil || got.Value != "en" || got.Path != "/" || !got.HttpOnly {
		t.Fatalf("cookie: %+v", got)
	}

	bad := url.Values{"lang": {"en"}, "next": {"https://evil.example/"}}
	r = Adult(httptest.NewRequest(http.MethodPost, "/lang", strings.NewReader(bad.Encode())))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	r.Header.Set("Sec-Fetch-Site", "same-origin")
	rec = httptest.NewRecorder()
	New(d).ServeHTTP(rec, r)
	if rec.Header().Get("Location") != "/" {
		t.Errorf("open redirect: %s", rec.Header().Get("Location"))
	}

	age := url.Values{"lang": {"en"}, "next": {"/age?next=/catalog"}}
	r = Adult(httptest.NewRequest(http.MethodPost, "/lang", strings.NewReader(age.Encode())))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	r.Header.Set("Sec-Fetch-Site", "same-origin")
	rec = httptest.NewRecorder()
	New(d).ServeHTTP(rec, r)
	if rec.Header().Get("Location") != "/age?next=/catalog" {
		t.Errorf("age next: %s", rec.Header().Get("Location"))
	}
}

func TestI18nNoindexUnchanged(t *testing.T) {
	d := deps()
	d.Flags = i18nOnFlags
	rec := reqLang(t, d, http.MethodGet, "/", "en")
	if !strings.Contains(rec.Body.String(), `content="noindex, nofollow"`) {
		t.Fatal("главная без noindex на en")
	}
	help := reqLang(t, d, http.MethodGet, "/help", "en")
	if strings.Contains(help.Body.String(), `content="noindex, nofollow"`) {
		t.Fatal("help стал noindex на en")
	}
}

func TestI18nAgeSwitcherAndLang(t *testing.T) {
	d := deps()
	d.Flags = i18nOnFlags
	r := httptest.NewRequest(http.MethodGet, "/age", nil)
	r.AddCookie(&http.Cookie{Name: i18n.CookieName, Value: "en"})
	rec := httptest.NewRecorder()
	New(d).ServeHTTP(rec, r)
	b := rec.Body.String()
	if rec.Code != 200 || !strings.Contains(b, `<html lang="en">`) || !strings.Contains(b, `action="/lang"`) {
		t.Fatalf("age en: %d", rec.Code)
	}
}

func TestAdminStaysRussianWithEnglishCookie(t *testing.T) {
	c, _ := newAdminClientWith(t, true, func(d *Deps) { d.Flags = i18nOnFlags })
	r := httptest.NewRequest(http.MethodGet, "/login", nil)
	r.AddCookie(&http.Cookie{Name: i18n.CookieName, Value: "en"})
	rec := c.do(r)
	b := rec.Body.String()
	if rec.Code != 200 || !strings.Contains(b, `<html lang="ru">`) {
		t.Fatalf("admin login lang: %d", rec.Code)
	}
	if strings.Contains(b, `<html lang="en">`) {
		t.Error("админка переключилась на en")
	}
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}

// Н8 (аудит 2026-11-23, ADR 0069): смена языка — только со своего сайта.
func TestLangCSRFOrigin(t *testing.T) {
	d := deps()
	d.Flags = i18nOnFlags
	d.BaseURL = "https://lainlinux.ru"
	post := func(h map[string]string) *httptest.ResponseRecorder {
		form := url.Values{"lang": {"en"}, "next": {"/catalog"}}
		r := httptest.NewRequest(http.MethodPost, "https://lainlinux.ru/lang", strings.NewReader(form.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		for k, v := range h {
			r.Header.Set(k, v)
		}
		rec := httptest.NewRecorder()
		New(d).ServeHTTP(rec, r)
		return rec
	}
	hasLang := func(rec *httptest.ResponseRecorder) bool {
		for _, ck := range rec.Result().Cookies() {
			if ck.Name == i18n.CookieName {
				return true
			}
		}
		return false
	}
	for name, h := range map[string]map[string]string{
		"fetch-metadata": {"Sec-Fetch-Site": "same-origin"},
		"origin":         {"Origin": "https://lainlinux.ru"},
		"referer":        {"Referer": "https://lainlinux.ru/catalog"},
	} {
		if rec := post(h); rec.Code != http.StatusSeeOther || !hasLang(rec) {
			t.Errorf("%s: свой сайт должен пройти: %d", name, rec.Code)
		}
	}
	for name, h := range map[string]map[string]string{
		"cross-site":   {"Sec-Fetch-Site": "cross-site", "Origin": "https://lainlinux.ru"},
		"same-site":    {"Sec-Fetch-Site": "same-site"},
		"evil-origin":  {"Origin": "https://evil.example"},
		"null-origin":  {"Origin": "null"},
		"evil-referer": {"Referer": "https://evil.example/x"},
		"no-headers":   {},
	} {
		if rec := post(h); rec.Code != http.StatusForbidden || hasLang(rec) {
			t.Errorf("%s: ожидался 403 без cookie, получено %d", name, rec.Code)
		}
	}
	// Межсайтовый GET: переход на next без смены языка.
	r := httptest.NewRequest(http.MethodGet, "https://lainlinux.ru/lang?lang=en&next=/catalog", nil)
	r.Header.Set("Sec-Fetch-Site", "cross-site")
	rec := httptest.NewRecorder()
	New(d).ServeHTTP(rec, r)
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/catalog" || hasLang(rec) {
		t.Fatalf("cross-site GET: %d %s cookie=%v", rec.Code, rec.Header().Get("Location"), hasLang(rec))
	}
	// Переход по ссылке из адресной строки/закладки (Sec-Fetch-Site: none) по-прежнему работает.
	r = httptest.NewRequest(http.MethodGet, "https://lainlinux.ru/lang?lang=en&next=/catalog", nil)
	r.Header.Set("Sec-Fetch-Site", "none")
	rec = httptest.NewRecorder()
	New(d).ServeHTTP(rec, r)
	if rec.Code != http.StatusSeeOther || !hasLang(rec) {
		t.Fatalf("GET none: %d cookie=%v", rec.Code, hasLang(rec))
	}
}

// /privacy и /terms только на русском: на английском интерфейсе — пометка, тело остаётся lang="ru"; баннер «черновик» на обоих языках.
func TestLegalEnglishNote(t *testing.T) {
	d := deps()
	d.Flags = i18nOnFlags
	for _, p := range []string{"/privacy", "/terms"} {
		en := reqLang(t, d, http.MethodGet, p, "en").Body.String()
		if !strings.Contains(en, "published in Russian only") || !strings.Contains(en, "not reviewed by a lawyer") || !strings.Contains(en, `<div class="legal-body" lang="ru">`) {
			t.Errorf("%s (en): нет пометки о русском тексте, баннера или lang=ru", p)
		}
		ru := reqLang(t, d, http.MethodGet, p, "").Body.String()
		if strings.Contains(ru, "published in Russian only") || !strings.Contains(ru, "не проверен юристом") {
			t.Errorf("%s (ru): лишняя английская пометка или нет баннера", p)
		}
	}
}
