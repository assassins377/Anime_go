package server

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"goanime/internal/auth"
)

// fakeAdmin: owner / «correct horse battery»; токены — «tok-N» дополненные до 43 символов.
type fakeAdmin struct {
	sessions map[string]bool
	n        int
	ips      []string
}

func (f *fakeAdmin) Login(_ context.Context, u, p, ip string) (string, error) {
	f.ips = append(f.ips, ip)
	if u == "flood" {
		return "", auth.ErrThrottled
	}
	if u != "owner" || p != "correct horse battery" {
		return "", auth.ErrInvalid
	}
	f.n++
	tok := strings.Repeat("t", 42) + string(rune('a'+f.n))
	f.sessions[tok] = true
	return tok, nil
}
func (f *fakeAdmin) Session(_ context.Context, tok string) (auth.Session, error) {
	if f.sessions[tok] {
		return auth.Session{UserID: 1, Username: "owner"}, nil
	}
	return auth.Session{}, auth.ErrNoSession
}
func (f *fakeAdmin) Logout(_ context.Context, tok string) error {
	delete(f.sessions, tok)
	return nil
}

type adminClient struct {
	t       *testing.T
	h       http.Handler
	cookies map[string]*http.Cookie
}

func newAdminClient(t *testing.T, secure bool) (*adminClient, *fakeAdmin) {
	fa := &fakeAdmin{sessions: map[string]bool{}}
	d := deps()
	d.Admin = fa
	d.SecureCookies = secure
	d.BaseURL = "https://hentaiplus.example"
	return &adminClient{t: t, h: New(d), cookies: map[string]*http.Cookie{}}, fa
}

func (c *adminClient) do(r *http.Request) *httptest.ResponseRecorder {
	c.t.Helper()
	Adult(r)
	for _, ck := range c.cookies {
		r.AddCookie(ck)
	}
	rec := httptest.NewRecorder()
	c.h.ServeHTTP(rec, r)
	for _, ck := range rec.Result().Cookies() {
		if ck.MaxAge < 0 {
			delete(c.cookies, ck.Name)
		} else {
			c.cookies[ck.Name] = ck
		}
	}
	return rec
}

func csrfFrom(t *testing.T, body string) string {
	t.Helper()
	i := strings.Index(body, `name="_csrf" value="`)
	if i < 0 {
		t.Fatalf("нет токена CSRF:\n%s", body)
	}
	s := body[i+len(`name="_csrf" value="`):]
	return s[:strings.Index(s, `"`)]
}

func (c *adminClient) post(path string, form url.Values, hdr map[string]string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(http.MethodPost, path, strings.NewReader(form.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	for k, v := range hdr {
		r.Header.Set(k, v)
	}
	return c.do(r)
}

func (c *adminClient) login(user, pass string, hdr map[string]string) *httptest.ResponseRecorder {
	g := c.do(httptest.NewRequest(http.MethodGet, "/login", nil))
	if g.Code != http.StatusOK {
		c.t.Fatalf("GET /login: %d", g.Code)
	}
	return c.post("/login", url.Values{"_csrf": {csrfFrom(c.t, g.Body.String())}, "username": {user}, "password": {pass}}, hdr)
}

func TestAdminRoutesOffByDefault(t *testing.T) {
	for _, p := range []string{"/login", "/admin"} {
		if c := raw(t, Adult(httptest.NewRequest(http.MethodGet, p, nil))).Code; c != http.StatusNotFound {
			t.Errorf("%s без APP_ADMIN: %d", p, c)
		}
	}
}

func TestAdminLoginPage(t *testing.T) {
	c, _ := newAdminClient(t, true)
	rec := c.do(httptest.NewRequest(http.MethodGet, "/login", nil))
	b := rec.Body.String()
	if rec.Code != 200 || !strings.Contains(b, `name="robots" content="noindex, nofollow"`) || !strings.Contains(b, `autocomplete="current-password"`) ||
		!strings.Contains(b, `name="viewport"`) || rec.Header().Get("Cache-Control") != "no-store" || rec.Header().Get("X-Robots-Tag") == "" {
		t.Fatalf("%d %v\n%s", rec.Code, rec.Header(), b)
	}
	// Без подтверждения возраста — общий барьер (303 на /age).
	r := httptest.NewRequest(http.MethodGet, "/login", nil)
	w := httptest.NewRecorder()
	c.h.ServeHTTP(w, r)
	if w.Code != http.StatusSeeOther || !strings.HasPrefix(w.Header().Get("Location"), "/age") {
		t.Fatalf("без age_ok: %d %s", w.Code, w.Header().Get("Location"))
	}
}

func TestAdminLoginFlow(t *testing.T) {
	c, fa := newAdminClient(t, true)
	// /admin без сессии → /login.
	if r := c.do(httptest.NewRequest(http.MethodGet, "/admin", nil)); r.Code != http.StatusSeeOther || r.Header().Get("Location") != "/login" {
		t.Fatalf("без сессии: %d %s", r.Code, r.Header().Get("Location"))
	}
	// Неверный пароль и неизвестное имя — одинаковый ответ.
	var bodies []string
	for _, u := range []string{"owner", "nobody"} {
		r := c.login(u, "wrong password!", nil)
		if r.Code != http.StatusUnauthorized || !strings.Contains(r.Body.String(), loginFailMsg) {
			t.Fatalf("%s: %d", u, r.Code)
		}
		bodies = append(bodies, strings.Replace(r.Body.String(), `value="`+u+`"`, "", 1))
		if _, ok := c.cookies[adminCookieSecure]; ok {
			t.Fatal("cookie сессии после неудачи")
		}
	}
	strip := func(s string) string { i := strings.Index(s, `name="_csrf"`); return s[:i] + s[i+80:] }
	if strip(bodies[0]) != strip(bodies[1]) {
		t.Error("ответы для существующего и несуществующего имени различаются")
	}
	if r := c.login("flood", "x", nil); r.Code != http.StatusTooManyRequests || r.Header().Get("Retry-After") == "" {
		t.Fatalf("throttle: %d", r.Code)
	}
	r := c.login("owner", "correct horse battery", nil)
	if r.Code != http.StatusSeeOther || r.Header().Get("Location") != "/admin" {
		t.Fatalf("вход: %d %s", r.Code, r.Body.String())
	}
	ck := c.cookies[adminCookieSecure]
	if ck == nil || !ck.HttpOnly || !ck.Secure || ck.SameSite != http.SameSiteLaxMode || ck.Path != "/" || ck.Domain != "" || ck.MaxAge != 0 {
		t.Fatalf("cookie сессии: %+v", ck)
	}
	first := ck.Value
	home := c.do(httptest.NewRequest(http.MethodGet, "/admin", nil))
	if home.Code != 200 || !strings.Contains(home.Body.String(), "owner") || home.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("/admin: %d", home.Code)
	}
	// GET /login с сессией → /admin; повторный вход ротирует сессию (старая отозвана).
	if r := c.do(httptest.NewRequest(http.MethodGet, "/login", nil)); r.Code != http.StatusSeeOther {
		t.Fatalf("GET /login с сессией: %d", r.Code)
	}
	// Повторный вход при живой сессии (токен CSRF — со страницы /admin).
	tok := csrfFrom(t, home.Body.String())
	r = c.post("/login", url.Values{"_csrf": {tok}, "username": {"owner"}, "password": {"correct horse battery"}}, nil)
	if r.Code != http.StatusSeeOther || c.cookies[adminCookieSecure].Value == first || fa.sessions[first] {
		t.Fatalf("ротация сессии: %d", r.Code)
	}
	// Выход: без CSRF — 403; с CSRF — сессия отозвана, cookie удалена.
	if r := c.post("/logout", url.Values{}, nil); r.Code != http.StatusForbidden {
		t.Fatalf("logout без CSRF: %d", r.Code)
	}
	cur := c.cookies[adminCookieSecure].Value
	if r := c.post("/logout", url.Values{"_csrf": {tok}}, nil); r.Code != http.StatusSeeOther || r.Header().Get("Location") != "/login" {
		t.Fatalf("logout: %d", r.Code)
	}
	if fa.sessions[cur] || c.cookies[adminCookieSecure] != nil {
		t.Fatal("после выхода сессия/cookie остались")
	}
	if r := c.do(httptest.NewRequest(http.MethodGet, "/admin", nil)); r.Code != http.StatusSeeOther {
		t.Fatalf("/admin после выхода: %d", r.Code)
	}
}

func TestAdminLoginCSRFAndOrigin(t *testing.T) {
	c, fa := newAdminClient(t, true)
	if r := c.post("/login", url.Values{"username": {"owner"}, "password": {"correct horse battery"}}, nil); r.Code != http.StatusForbidden {
		t.Fatalf("без CSRF: %d", r.Code)
	}
	for _, h := range []map[string]string{
		{"Origin": "https://evil.example"},
		{"Sec-Fetch-Site": "cross-site"},
		{"Sec-Fetch-Site": "same-site"},
		{"Origin": "null"},
	} {
		if r := c.login("owner", "correct horse battery", h); r.Code != http.StatusForbidden {
			t.Errorf("%v: %d", h, r.Code)
		}
	}
	if len(fa.sessions) != 0 {
		t.Fatal("сессия создана при чужом Origin")
	}
	if r := c.login("owner", "correct horse battery", map[string]string{"Origin": "https://hentaiplus.example", "Sec-Fetch-Site": "same-origin"}); r.Code != http.StatusSeeOther {
		t.Fatalf("свой Origin: %d", r.Code)
	}
}

func TestAdminDevCookieName(t *testing.T) {
	c, _ := newAdminClient(t, false)
	c.login("owner", "correct horse battery", nil)
	if ck := c.cookies[adminCookieDev]; ck == nil || ck.Secure || !ck.HttpOnly {
		t.Fatalf("dev cookie: %+v", ck)
	}
}

func TestIPKey(t *testing.T) {
	r := httptest.NewRequest(http.MethodGet, "/", nil)
	r.RemoteAddr = "[2001:db8:1:2:3:4:5:6]:1234"
	if k := ipKey(r, false); k != "2001:db8:1:2::/64" {
		t.Fatal(k)
	}
	r.RemoteAddr = "203.0.113.7:1"
	if k := ipKey(r, false); k != "203.0.113.7" {
		t.Fatal(k)
	}
}
