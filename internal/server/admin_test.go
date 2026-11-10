package server

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"goanime/internal/auth"
)

// fakeAdmin: owner / «correct horse battery»; TOTP — код «123456» (каждый раз новый шаг допустим,
// повтор того же кода подряд — отказ), код восстановления «AAAA-BBBB-CCCC-DDDD».
type fakeAdmin struct {
	sessions map[string]bool // токен → повышена (MFA)
	n        int
	ips      []string
	hasTOTP  bool
	lastCode string
	role     string // пусто — auth.RoleAdmin
}

func (f *fakeAdmin) newTok(mfa bool) string {
	f.n++
	tok := strings.Repeat("t", 40) + fmt.Sprintf("%03d", f.n)
	f.sessions[tok] = mfa
	return tok
}

func (f *fakeAdmin) Login(_ context.Context, u, p, ip string) (string, error) {
	f.ips = append(f.ips, ip)
	if u == "flood" {
		return "", auth.ErrThrottled
	}
	if u != "owner" || p != "correct horse battery" {
		return "", auth.ErrInvalid
	}
	return f.newTok(false), nil
}
func (f *fakeAdmin) Session(_ context.Context, tok string) (auth.Session, error) {
	mfa, ok := f.sessions[tok]
	if !ok {
		return auth.Session{}, auth.ErrNoSession
	}
	role := f.role
	if role == "" {
		role = auth.RoleAdmin
	}
	return auth.Session{UserID: 1, Username: "owner", MFA: mfa, HasTOTP: f.hasTOTP, Role: role}, nil
}
func (f *fakeAdmin) Logout(_ context.Context, tok string) error {
	delete(f.sessions, tok)
	return nil
}
func (f *fakeAdmin) BeginEnroll(_ context.Context, tok string) (auth.Enrollment, error) {
	if f.hasTOTP || f.sessions[tok] {
		return auth.Enrollment{}, auth.ErrMFAState
	}
	return auth.Enrollment{URI: "otpauth://totp/Hentaiplus:owner?secret=GEZDGNBVGY3TQOJQ", Secret: "GEZD GNBV GY3T QOJQ"}, nil
}
func (f *fakeAdmin) CompleteEnroll(_ context.Context, tok, code string) (string, []string, error) {
	if code != "123456" {
		return "", nil, auth.ErrInvalid
	}
	f.hasTOTP, f.lastCode = true, code
	delete(f.sessions, tok)
	return f.newTok(true), []string{"AAAA-BBBB-CCCC-DDDD"}, nil
}
func (f *fakeAdmin) VerifyMFA(_ context.Context, tok, code string) (string, error) {
	if code == "000000" {
		return "", auth.ErrThrottled
	}
	if (code != "123456" && code != "AAAA-BBBB-CCCC-DDDD") || code == f.lastCode {
		return "", auth.ErrInvalid
	}
	f.lastCode = code
	delete(f.sessions, tok)
	return f.newTok(true), nil
}

// Reauth: «654321» — верно, «000000» — лимит (сессия отзывается), иначе — неверно.
func (f *fakeAdmin) Reauth(_ context.Context, tok, code string) error {
	if !f.sessions[tok] {
		return auth.ErrNoSession
	}
	switch code {
	case "654321":
		return nil
	case "000000":
		delete(f.sessions, tok)
		return auth.ErrThrottled
	}
	return auth.ErrInvalid
}

type adminClient struct {
	cat     *fakeAdminCatalog
	media   *fakeAdminMedia
	rights  *fakeAdminRights
	t       *testing.T
	h       http.Handler
	cookies map[string]*http.Cookie
}

func newAdminClient(t *testing.T, secure bool) (*adminClient, *fakeAdmin) {
	return newAdminClientWith(t, secure, nil)
}

// newAdminClientWith — то же, с правкой Deps до сборки сервера.
func newAdminClientWith(t *testing.T, secure bool, edit func(*Deps)) (*adminClient, *fakeAdmin) {
	fa := &fakeAdmin{sessions: map[string]bool{}}
	d := deps()
	d.Admin = fa
	cat := newFakeAdminCatalog()
	d.AdminCatalog = cat
	media := newFakeAdminMedia()
	d.AdminMedia = media
	rights := &fakeAdminRights{cat: cat}
	d.AdminRights = rights
	d.SecureCookies = secure
	d.BaseURL = "https://hentaiplus.example"
	if edit != nil {
		edit(&d)
	}
	return &adminClient{cat: cat, media: media, rights: rights, t: t, h: New(d), cookies: map[string]*http.Cookie{}}, fa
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
	// Пароль без второго фактора: /admin недоступен, обязательная настройка TOTP.
	if r := c.do(httptest.NewRequest(http.MethodGet, "/admin", nil)); r.Code != http.StatusSeeOther || r.Header().Get("Location") != "/admin/totp/setup" {
		t.Fatalf("/admin без TOTP: %d %s", r.Code, r.Header().Get("Location"))
	}
	setup := c.do(httptest.NewRequest(http.MethodGet, "/admin/totp/setup", nil))
	if setup.Code != 200 || !strings.Contains(setup.Body.String(), "<svg class=\"qr\"") || !strings.Contains(setup.Body.String(), "GEZD GNBV") {
		t.Fatalf("настройка: %d", setup.Code)
	}
	st := csrfFrom(t, setup.Body.String())
	if r := c.post("/admin/totp/setup", url.Values{"_csrf": {st}, "code": {"111111"}}, nil); r.Code != http.StatusUnauthorized || !strings.Contains(r.Body.String(), codeFailMsg) {
		t.Fatalf("неверный код настройки: %d", r.Code)
	}
	rc := c.post("/admin/totp/setup", url.Values{"_csrf": {st}, "code": {"123456"}}, nil)
	if rc.Code != 200 || !strings.Contains(rc.Body.String(), "AAAA-BBBB-CCCC-DDDD") || rc.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("коды восстановления: %d", rc.Code)
	}
	if c.cookies[adminCookieSecure].Value == first || fa.sessions[first] {
		t.Fatal("сессия не ротирована при повышении")
	}
	first = c.cookies[adminCookieSecure].Value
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
	if _, alive := fa.sessions[first]; r.Code != http.StatusSeeOther || c.cookies[adminCookieSecure].Value == first || alive {
		t.Fatalf("ротация сессии: %d", r.Code)
	}
	// TOTP уже включён: /admin → /admin/totp; повтор кода — отказ; новый код — вход.
	if r := c.do(httptest.NewRequest(http.MethodGet, "/admin", nil)); r.Header().Get("Location") != "/admin/totp" {
		t.Fatalf("/admin с TOTP без кода: %s", r.Header().Get("Location"))
	}
	if r := c.do(httptest.NewRequest(http.MethodGet, "/admin/totp/setup", nil)); r.Header().Get("Location") != "/admin/totp" {
		t.Fatalf("повторная настройка: %d %s", r.Code, r.Header().Get("Location"))
	}
	v := c.do(httptest.NewRequest(http.MethodGet, "/admin/totp", nil))
	if v.Code != 200 || !strings.Contains(v.Body.String(), `autocomplete="one-time-code"`) {
		t.Fatalf("/admin/totp: %d", v.Code)
	}
	tok = csrfFrom(t, v.Body.String())
	if r := c.post("/admin/totp", url.Values{"_csrf": {tok}, "code": {"123456"}}, nil); r.Code != http.StatusUnauthorized {
		t.Fatalf("повтор кода: %d", r.Code)
	}
	if r := c.post("/admin/totp", url.Values{"_csrf": {tok}, "code": {"AAAA-BBBB-CCCC-DDDD"}}, nil); r.Code != http.StatusSeeOther || r.Header().Get("Location") != "/admin" {
		t.Fatalf("код восстановления: %d", r.Code)
	}
	if r := c.do(httptest.NewRequest(http.MethodGet, "/admin/totp", nil)); r.Header().Get("Location") != "/admin" {
		t.Fatal("повышенная сессия на /admin/totp должна уходить в /admin")
	}
	// Выход: без CSRF — 403; с CSRF — сессия отозвана, cookie удалена.
	if r := c.post("/logout", url.Values{}, nil); r.Code != http.StatusForbidden {
		t.Fatalf("logout без CSRF: %d", r.Code)
	}
	cur := c.cookies[adminCookieSecure].Value
	if r := c.post("/logout", url.Values{"_csrf": {tok}}, nil); r.Code != http.StatusSeeOther || r.Header().Get("Location") != "/login" {
		t.Fatalf("logout: %d", r.Code)
	}
	if _, alive := fa.sessions[cur]; alive || c.cookies[adminCookieSecure] != nil {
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

func TestAdminMFAThrottleLogsOut(t *testing.T) {
	c, fa := newAdminClient(t, true)
	fa.hasTOTP = true
	c.login("owner", "correct horse battery", nil)
	v := c.do(httptest.NewRequest(http.MethodGet, "/admin/totp", nil))
	r := c.post("/admin/totp", url.Values{"_csrf": {csrfFrom(t, v.Body.String())}, "code": {"000000"}}, nil)
	if r.Code != http.StatusTooManyRequests || c.cookies[adminCookieSecure] != nil {
		t.Fatalf("лимит кодов: %d %v", r.Code, c.cookies[adminCookieSecure])
	}
	if r := c.do(httptest.NewRequest(http.MethodGet, "/admin/totp", nil)); r.Header().Get("Location") != "/login" {
		t.Fatalf("без сессии /admin/totp → /login: %s", r.Header().Get("Location"))
	}
}
