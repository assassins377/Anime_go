package server

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

func raw(t *testing.T, r *http.Request) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	New(deps()).ServeHTTP(rec, r)
	return rec
}

func TestAgeGateRedirectsWithoutCookie(t *testing.T) {
	for _, p := range []string{"/", "/catalog?kind=ova", "/anime/lantern", "/anime/no-such", "/nope", "/genres"} {
		for _, m := range []string{http.MethodGet, http.MethodHead} {
			rec := raw(t, httptest.NewRequest(m, p, nil))
			if rec.Code != http.StatusSeeOther {
				t.Errorf("%s %s: %d", m, p, rec.Code)
				continue
			}
			want := "/age?next=" + url.QueryEscape(p)
			if loc := rec.Header().Get("Location"); loc != want {
				t.Errorf("%s: Location %q, ждали %q", p, loc, want)
			}
			if strings.Contains(rec.Body.String(), "Фонарь") {
				t.Errorf("%s: контент каталога до подтверждения", p)
			}
		}
	}
}

func TestAgeExemptPaths(t *testing.T) {
	for _, p := range []string{"/livez", "/age", "/help", "/privacy", "/terms"} {
		if c := raw(t, httptest.NewRequest(http.MethodGet, p, nil)).Code; c != http.StatusOK {
			t.Errorf("%s: %d", p, c)
		}
	}
}

func TestAgePostWithoutCookieForbidden(t *testing.T) {
	r := httptest.NewRequest(http.MethodPost, "/catalog", nil)
	if c := raw(t, r).Code; c != http.StatusForbidden {
		t.Fatalf("POST без подтверждения: %d", c)
	}
}

// confirm проходит GET /age (cookie и токен CSRF), затем POST /age.
func confirm(t *testing.T, next string, withToken bool, extra url.Values) *httptest.ResponseRecorder {
	t.Helper()
	g := raw(t, httptest.NewRequest(http.MethodGet, "/age?next="+url.QueryEscape(next), nil))
	if g.Code != 200 {
		t.Fatalf("GET /age: %d", g.Code)
	}
	b := g.Body.String()
	i := strings.Index(b, `name="_csrf" value="`)
	if i < 0 {
		t.Fatal("нет поля _csrf")
	}
	tok := b[i+len(`name="_csrf" value="`):]
	tok = tok[:strings.Index(tok, `"`)]
	form := url.Values{"next": {next}, "confirm": {"yes"}}
	for k, v := range extra {
		form[k] = v
	}
	if withToken {
		form.Set("_csrf", tok)
	}
	r := httptest.NewRequest(http.MethodPost, "/age", strings.NewReader(form.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	for _, c := range g.Result().Cookies() {
		r.AddCookie(c)
	}
	return raw(t, r)
}

func TestAgeConfirmFlow(t *testing.T) {
	rec := confirm(t, "/catalog?kind=ova", true, nil)
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/catalog?kind=ova" {
		t.Fatalf("%d %q", rec.Code, rec.Header().Get("Location"))
	}
	var ck *http.Cookie
	for _, c := range rec.Result().Cookies() {
		if c.Name == AgeCookie {
			ck = c
		}
	}
	if ck == nil || !ck.HttpOnly || ck.MaxAge != 30*24*3600 || ck.SameSite != http.SameSiteLaxMode || ck.Path != "/" {
		t.Fatalf("cookie: %+v", ck)
	}
	r := httptest.NewRequest(http.MethodGet, "/catalog", nil)
	r.AddCookie(ck)
	if c := raw(t, r).Code; c != 200 {
		t.Fatalf("с cookie: %d", c)
	}
}

func TestAgeCSRFRequired(t *testing.T) {
	if c := confirm(t, "/", false, nil).Code; c != http.StatusForbidden {
		t.Fatalf("без CSRF: %d", c)
	}
	if c := confirm(t, "/", false, url.Values{"_csrf": {"forged"}}).Code; c != http.StatusForbidden {
		t.Fatalf("поддельный CSRF: %d", c)
	}
}

func TestAgeNoConfirmShowsFormAgain(t *testing.T) {
	rec := confirm(t, "/", true, url.Values{"confirm": {"no"}})
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "Мне есть 18") {
		t.Fatalf("%d", rec.Code)
	}
	for _, c := range rec.Result().Cookies() {
		if c.Name == AgeCookie {
			t.Fatal("cookie выдан без подтверждения")
		}
	}
}

func TestSafeNext(t *testing.T) {
	for in, want := range map[string]string{
		"/catalog?kind=ova":            "/catalog?kind=ova",
		"https://evil.com/":            "/",
		"//evil.com":                   "/",
		"/\\evil.com":                  "/",
		"":                             "/",
		"javascript:alert(1)":          "/",
		"/age?next=/x":                 "/",
		"catalog":                      "/",
		"/a\r\nSet-Cookie:x":           "/",
		"/" + strings.Repeat("a", 600): "/",
	} {
		if got := SafeNext(in); got != want {
			t.Errorf("SafeNext(%q) = %q, ждали %q", in, got, want)
		}
	}
	if loc := confirm(t, "https://evil.com/", true, nil).Header().Get("Location"); loc != "/" {
		t.Fatalf("внешний next: %q", loc)
	}
}
