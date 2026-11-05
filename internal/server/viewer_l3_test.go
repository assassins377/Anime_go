package server

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"goanime/internal/flags"
	"goanime/internal/viewer"
)

// Fake-реализация L3-методов (ADR 0016): номера сессий и никнеймы в памяти.

func (f *fakeViewers) sid(tok string) int64 {
	if f.sessIDs == nil {
		f.sessIDs = map[string]int64{}
	}
	if id, ok := f.sessIDs[tok]; ok {
		return id
	}
	id := int64(len(f.sessIDs) + 100)
	f.sessIDs[tok] = id
	return id
}

func (f *fakeViewers) SetNickname(_ context.Context, tok, nick string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	e, ok := f.sessions[tok]
	if !ok {
		return "", viewer.ErrNoSession
	}
	n, err := viewer.NormalizeNickname(nick)
	if err != nil {
		return "", err
	}
	if f.nicks == nil {
		f.nicks = map[string]string{}
	}
	for oe, on := range f.nicks {
		if oe != e && n != "" && strings.EqualFold(on, n) {
			return "", viewer.ErrNicknameTaken
		}
	}
	f.nicks[e] = n
	return n, nil
}

func (f *fakeViewers) Sessions(_ context.Context, tok string) ([]viewer.SessionInfo, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	e, ok := f.sessions[tok]
	if !ok {
		return nil, viewer.ErrNoSession
	}
	var out []viewer.SessionInfo
	for t, se := range f.sessions {
		if se == e {
			out = append(out, viewer.SessionInfo{ID: f.sid(t), Device: "Firefox · Linux", Current: t == tok})
		}
	}
	return out, nil
}

func (f *fakeViewers) RevokeSession(_ context.Context, tok string, id int64) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	e, ok := f.sessions[tok]
	if !ok {
		return false, viewer.ErrNoSession
	}
	for t, se := range f.sessions {
		if se == e && f.sid(t) == id {
			delete(f.sessions, t)
			return t == tok, nil
		}
	}
	return false, viewer.ErrNotFound
}

func (f *fakeViewers) RevokeOtherSessions(_ context.Context, tok string) (int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	e, ok := f.sessions[tok]
	if !ok {
		return 0, viewer.ErrNoSession
	}
	var n int64
	for t, se := range f.sessions {
		if se == e && t != tok {
			delete(f.sessions, t)
			n++
		}
	}
	return n, nil
}

func (f *fakeViewers) LogoutAll(_ context.Context, tok string) (int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	e, ok := f.sessions[tok]
	if !ok {
		return 0, viewer.ErrNoSession
	}
	var n int64
	for t, se := range f.sessions {
		if se == e {
			delete(f.sessions, t)
			n++
		}
	}
	return n, nil
}

// loginOther — ещё один вход того же или другого зрителя в обход HTTP (другое устройство).
func (f *fakeViewers) loginOther(email string) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	t := f.tok()
	f.sessions[t] = email
	return t
}

func TestViewerNickname(t *testing.T) {
	c, fv := viewerClient(t, nil)
	fv.add("a@example.com", "correct horse battery")
	fv.add("b@example.com", "correct horse battery")
	c.viewerLogin("a@example.com", "correct horse battery", "")
	csrf := csrfFrom(t, c.get("/account").Body.String())
	if r := c.post("/account/nickname", url.Values{"nickname": {"Nya"}}, nil); r.Code != http.StatusForbidden {
		t.Fatalf("без CSRF: %d", r.Code)
	}
	for _, bad := range []string{"ab", "admin", "<script>", "Nyaша", "_lead", strings.Repeat("x", 25)} {
		r := c.post("/account/nickname", url.Values{"_csrf": {csrf}, "nickname": {bad}}, nil)
		if r.Code != http.StatusUnprocessableEntity || strings.Contains(r.Body.String(), "<script>") {
			t.Fatalf("%q: %d", bad, r.Code)
		}
	}
	if r := c.post("/account/nickname", url.Values{"_csrf": {csrf}, "nickname": {"  Neko_Fan  "}}, nil); r.Code != http.StatusSeeOther || r.Header().Get("Location") != "/account?ok=nick" {
		t.Fatalf("сохранение: %d %s", r.Code, r.Header().Get("Location"))
	}
	if fv.nicks["a@example.com"] != "Neko_Fan" {
		t.Fatalf("никнейм: %q", fv.nicks["a@example.com"])
	}
	if b := c.get("/account").Body.String(); !strings.Contains(b, `value="Neko_Fan"`) {
		t.Fatal("никнейм не показан")
	}
	// Занятый (без регистра) — 409 у другого зрителя.
	fv.nicks["b@example.com"] = "Kitsune"
	if r := c.post("/account/nickname", url.Values{"_csrf": {csrf}, "nickname": {"kitsune"}}, nil); r.Code != http.StatusConflict {
		t.Fatalf("занят: %d", r.Code)
	}
	// Убрать.
	if r := c.post("/account/nickname", url.Values{"_csrf": {csrf}, "nickname": {""}}, nil); r.Code != http.StatusSeeOther || fv.nicks["a@example.com"] != "" {
		t.Fatalf("убрать: %d", r.Code)
	}
	// Без сессии — на вход.
	delete(c.cookies, viewerCookieSecure)
	if r := c.post("/account/nickname", url.Values{"_csrf": {csrf}, "nickname": {"Neko"}}, nil); r.Header().Get("Location") != "/account/login" {
		t.Fatalf("гость: %d %s", r.Code, r.Header().Get("Location"))
	}
}

// TestViewerOwnSessions — список, завершение одного (чужой номер — как несуществующий), остальных и всех.
func TestViewerOwnSessions(t *testing.T) {
	c, fv := viewerClient(t, nil)
	fv.add("a@example.com", "correct horse battery")
	fv.add("b@example.com", "correct horse battery")
	c.viewerLogin("a@example.com", "correct horse battery", "")
	cur := c.cookies[viewerCookieSecure].Value
	other := fv.loginOther("a@example.com")
	other2 := fv.loginOther("a@example.com")
	foreign := fv.loginOther("b@example.com")
	g := c.get("/account")
	body := g.Body.String()
	csrf := csrfFrom(t, body)
	if g.Header().Get("Cache-Control") != "no-store" || strings.Count(body, "account-session\"") != 3 || !strings.Contains(body, "это устройство") {
		t.Fatalf("список: %s", g.Header().Get("Cache-Control"))
	}
	if strings.Contains(body, fmt.Sprintf("/account/sessions/%d/revoke", fv.sid(cur))) {
		t.Fatal("кнопка завершения текущей сессии")
	}
	if r := c.post(fmt.Sprintf("/account/sessions/%d/revoke", fv.sid(other)), url.Values{}, nil); r.Code != http.StatusForbidden {
		t.Fatalf("без CSRF: %d", r.Code)
	}
	// IDOR: номер сессии другого зрителя.
	if r := c.post(fmt.Sprintf("/account/sessions/%d/revoke", fv.sid(foreign)), url.Values{"_csrf": {csrf}}, nil); r.Header().Get("Location") != "/account?e=session" {
		t.Fatalf("чужая: %d %s", r.Code, r.Header().Get("Location"))
	}
	if _, err := fv.Session(context.Background(), foreign); err != nil {
		t.Fatal("чужая сессия завершена")
	}
	for _, bad := range []string{"0", "-1", "abc", "99999999999999999999"} {
		if r := c.post("/account/sessions/"+bad+"/revoke", url.Values{"_csrf": {csrf}}, nil); r.Header().Get("Location") != "/account?e=session" {
			t.Fatalf("%s: %d", bad, r.Code)
		}
	}
	if r := c.post(fmt.Sprintf("/account/sessions/%d/revoke", fv.sid(other)), url.Values{"_csrf": {csrf}}, nil); r.Header().Get("Location") != "/account?ok=session" {
		t.Fatalf("своя: %d %s", r.Code, r.Header().Get("Location"))
	}
	if _, err := fv.Session(context.Background(), other); err == nil {
		t.Fatal("сессия жива")
	}
	if r := c.post("/account/sessions/revoke-others", url.Values{"_csrf": {csrf}}, nil); r.Header().Get("Location") != "/account?ok=others" {
		t.Fatalf("остальные: %d", r.Code)
	}
	if _, err := fv.Session(context.Background(), other2); err == nil {
		t.Fatal("other2 жива")
	}
	if _, err := fv.Session(context.Background(), cur); err != nil {
		t.Fatal("текущая завершена")
	}
	if r := c.post("/account/logout-all", url.Values{"_csrf": {csrf}}, nil); r.Header().Get("Location") != "/account/login?ok=outall" {
		t.Fatalf("везде: %d %s", r.Code, r.Header().Get("Location"))
	}
	if _, err := fv.Session(context.Background(), cur); err == nil {
		t.Fatal("текущая жива после выхода везде")
	}
	if _, err := fv.Session(context.Background(), foreign); err != nil {
		t.Fatal("выход везде задел другого зрителя")
	}
	if r := c.get("/account"); r.Code != http.StatusSeeOther {
		t.Fatalf("после выхода: %d", r.Code)
	}
}

// TestViewerHeaderAuthUI — «Войти»/никнейм в шапке только при auth_ui; персональная шапка не кэшируется.
func TestViewerHeaderAuthUI(t *testing.T) {
	off, fv0 := viewerClient(t, nil)
	fv0.add("a@example.com", "correct horse battery")
	off.viewerLogin("a@example.com", "correct horse battery", "")
	if b := off.get("/").Body.String(); strings.Contains(b, `href="/account"`) || strings.Contains(b, `href="/account/login"`) {
		t.Fatal("ссылки аккаунта при выключенном auth_ui")
	}
	c, fv := viewerClient(t, func(d *Deps) {
		d.Flags = flags.File{Flags: map[string]flags.Flag{"auth_ui": {Default: true}}}
	})
	fv.add("a@example.com", "correct horse battery")
	if b := c.get("/").Body.String(); !strings.Contains(b, `href="/account/login"`) {
		t.Fatal("нет «Войти» для гостя")
	}
	c.viewerLogin("a@example.com", "correct horse battery", "")
	fv.nicks = map[string]string{"a@example.com": "Neko"}
	r := c.get("/")
	if !strings.Contains(r.Body.String(), `href="/account"`) || strings.Contains(r.Body.String(), `href="/account/login"`) {
		t.Fatal("нет ссылки на аккаунт")
	}
	if !strings.Contains(r.Header().Get("Cache-Control"), "no-store") || !strings.Contains(r.Header().Get("Vary"), "Cookie") {
		t.Fatalf("кэш: %v", r.Header())
	}
}
