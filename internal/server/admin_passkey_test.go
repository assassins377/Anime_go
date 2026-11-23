package server

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"goanime/internal/auth"
)

// fakePasskeys — ключи в памяти: ответ "good" повышает сессию через fakeAdmin, "throttle" — лимит.
type fakePasskeys struct {
	fa   *fakeAdmin
	has  bool
	keys []auth.Passkey
}

func (f *fakePasskeys) Has(context.Context, string) bool { return f.has }
func (f *fakePasskeys) LoginOptions(_ context.Context, tok string) ([]byte, error) {
	if !f.has {
		return nil, auth.ErrNoPasskey
	}
	return []byte(`{"publicKey":{"challenge":"Y2hhbGxlbmdl"}}`), nil
}
func (f *fakePasskeys) Login(_ context.Context, tok string, body []byte) (string, error) {
	switch string(body) {
	case "good":
		delete(f.fa.sessions, tok)
		return f.fa.newTok(true), nil
	case "throttle":
		delete(f.fa.sessions, tok)
		return "", auth.ErrThrottled
	}
	return "", auth.ErrInvalid
}
func (f *fakePasskeys) RegisterOptions(_ context.Context, tok, code string) ([]byte, error) {
	if err := f.fa.Reauth(context.Background(), tok, code); err != nil {
		return nil, err
	}
	return []byte(`{"publicKey":{"challenge":"cmVn"}}`), nil
}
func (f *fakePasskeys) Register(_ context.Context, tok, name string, body []byte, _ auth.Actor) (int64, error) {
	if string(body) != "good" {
		return 0, auth.ErrInvalid
	}
	f.keys = append(f.keys, auth.Passkey{ID: int64(len(f.keys) + 1), Name: name})
	return int64(len(f.keys)), nil
}
func (f *fakePasskeys) DiscoverOptions(_ context.Context, tok, _ string) ([]byte, string, error) {
	if tok == "" {
		tok = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRS" // 43
	}
	return []byte(`{"publicKey":{"challenge":"Y2hhbGxlbmdl"}}`), tok, nil
}
func (f *fakePasskeys) DiscoverLogin(_ context.Context, tok string, body []byte, _ string) (string, error) {
	switch string(body) {
	case "good":
		if f.fa != nil {
			return f.fa.newTok(false), nil
		}
		return "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRS", nil
	case "throttle":
		return "", auth.ErrThrottled
	}
	return "", auth.ErrInvalid
}
func (f *fakePasskeys) List(context.Context, string) ([]auth.Passkey, error) { return f.keys, nil }
func (f *fakePasskeys) ConfirmOptions(_ context.Context, _, action, targetType string, targetID int64, _ map[string]any, _ auth.Actor) ([]byte, error) {
	if !f.has {
		return nil, auth.ErrNoPasskey
	}
	_ = action
	_ = targetType
	_ = targetID
	return []byte(`{"publicKey":{"challenge":"Y29uZmlybQ"}}`), nil
}
func (f *fakePasskeys) Confirm(_ context.Context, _, action, targetType string, targetID int64, _ map[string]any, body []byte, _ auth.Actor) error {
	_ = action
	_ = targetType
	_ = targetID
	if !f.has {
		return auth.ErrNoPasskey
	}
	if string(body) == "good" {
		return nil
	}
	if string(body) == "throttle" {
		return auth.ErrThrottled
	}
	return auth.ErrInvalid
}
func (f *fakePasskeys) Revoke(_ context.Context, tok, code string, id int64, _ auth.Actor) error {
	if err := f.fa.Reauth(context.Background(), tok, code); err != nil {
		return err
	}
	if id != 1 {
		return auth.ErrNotFound
	}
	f.keys = nil
	return nil
}

func passkeyClient(t *testing.T, has bool) (*adminClient, *fakePasskeys) {
	t.Helper()
	fp := &fakePasskeys{has: has}
	c, fa := newAdminClientWith(t, true, func(d *Deps) { d.Passkeys = fp })
	fp.fa = fa
	fa.hasTOTP = true
	c.login("owner", "correct horse battery", nil)
	return c, fp
}

func TestPasskeyLoginHTTP(t *testing.T) {
	c, _ := passkeyClient(t, true)
	v := c.get("/admin/totp")
	body := v.Body.String()
	if !strings.Contains(body, "data-passkey-login") || !strings.Contains(body, `action="/admin/totp"`) || !strings.Contains(body, "/static/passkey.js") {
		t.Fatal("страница второго фактора: нет ключа или резерва по коду")
	}
	tok := csrfFrom(t, body)
	if r := c.post("/admin/passkey/options", url.Values{"_csrf": {tok}}, nil); r.Code != 200 || r.Header().Get("Cache-Control") != "no-store" || !strings.HasPrefix(r.Header().Get("Content-Type"), "application/json") {
		t.Fatalf("параметры: %d %v", r.Code, r.Header())
	}
	for _, h := range []map[string]string{{"Origin": "https://evil.example"}, {"Sec-Fetch-Site": "cross-site"}} {
		if r := c.post("/admin/passkey", url.Values{"_csrf": {tok}, "credential": {"good"}}, h); r.Code != http.StatusForbidden {
			t.Fatalf("%v: %d", h, r.Code)
		}
	}
	if r := c.post("/admin/passkey", url.Values{"credential": {"good"}}, nil); r.Code != http.StatusForbidden {
		t.Fatalf("без CSRF: %d", r.Code)
	}
	before := c.cookies[adminCookieSecure].Value
	if r := c.post("/admin/passkey", url.Values{"_csrf": {tok}, "credential": {"bad"}}, nil); r.Code != http.StatusUnauthorized || c.cookies[adminCookieSecure].Value != before {
		t.Fatalf("неверный ответ: %d", r.Code)
	}
	if r := c.get("/admin"); r.Header().Get("Location") != "/admin/totp" {
		t.Fatal("отказ открыл админку")
	}
	if r := c.post("/admin/passkey", url.Values{"_csrf": {tok}, "credential": {"good"}}, nil); r.Header().Get("Location") != "/admin" || c.cookies[adminCookieSecure].Value == before {
		t.Fatalf("вход: %d %s", r.Code, r.Header().Get("Location"))
	}
	if r := c.get("/admin"); r.Code != 200 {
		t.Fatalf("админка: %d", r.Code)
	}
	// Повышенной сессии вход по ключу не нужен.
	if r := c.post("/admin/passkey", url.Values{"_csrf": {tok}, "credential": {"good"}}, nil); r.Header().Get("Location") != "/admin" || r.Code != http.StatusSeeOther {
		t.Fatalf("повторно: %d", r.Code)
	}
}

func TestPasskeyThrottleHTTP(t *testing.T) {
	c, _ := passkeyClient(t, true)
	tok := csrfFrom(t, c.get("/admin/totp").Body.String())
	if r := c.post("/admin/passkey", url.Values{"_csrf": {tok}, "credential": {"throttle"}}, nil); r.Code != http.StatusTooManyRequests || c.cookies[adminCookieSecure] != nil {
		t.Fatalf("лимит: %d", r.Code)
	}
}

func TestPasskeyNoKeysTOTPOnly(t *testing.T) {
	c, _ := passkeyClient(t, false)
	body := c.get("/admin/totp").Body.String()
	if strings.Contains(body, "data-passkey-login") {
		t.Fatal("кнопка ключа без ключей")
	}
	if r := c.post("/admin/passkey/options", url.Values{"_csrf": {csrfFrom(t, body)}}, nil); r.Code != http.StatusConflict {
		t.Fatalf("параметры без ключей: %d", r.Code)
	}
	// Без настроенных ключей (Deps.Passkeys = nil) маршрутов нет.
	c2, fa := newAdminClientWith(t, true, nil)
	fa.hasTOTP = true
	c2.login("owner", "correct horse battery", nil)
	if r := c2.post("/admin/passkey/options", url.Values{"_csrf": {csrfFrom(t, c2.get("/admin/totp").Body.String())}}, nil); r.Code != http.StatusNotFound {
		t.Fatalf("без APP_WEBAUTHN: %d", r.Code)
	}
}

func TestPasskeyManageHTTP(t *testing.T) {
	c, fp := passkeyClient(t, false)
	// Без второго фактора — на /admin/totp.
	if r := c.get("/admin/passkeys"); r.Header().Get("Location") != "/admin/totp" {
		t.Fatalf("без второго фактора: %d", r.Code)
	}
	tok := csrfFrom(t, c.get("/admin/totp").Body.String())
	if r := c.post("/admin/totp", url.Values{"_csrf": {tok}, "code": {"123456"}}, nil); r.Code != http.StatusSeeOther {
		t.Fatal(r.Code)
	}
	p := c.get("/admin/passkeys")
	if p.Code != 200 || !strings.Contains(p.Body.String(), "data-passkey-register") || !strings.Contains(p.Body.String(), `href="/admin/passkeys"`) {
		t.Fatalf("страница: %d", p.Code)
	}
	tok = csrfFrom(t, p.Body.String())
	if r := c.post("/admin/passkeys/options", url.Values{"_csrf": {tok}, "code": {"111111"}}, nil); r.Code != http.StatusUnauthorized || !strings.Contains(r.Body.String(), `"code"`) {
		t.Fatalf("неверный код: %d", r.Code)
	}
	if r := c.post("/admin/passkeys/options", url.Values{"_csrf": {tok}, "code": {"654321"}}, nil); r.Code != 200 {
		t.Fatalf("параметры: %d", r.Code)
	}
	if r := c.post("/admin/passkeys", url.Values{"_csrf": {tok}, "name": {"Ключ <b>"}, "credential": {"bad"}}, nil); r.Header().Get("Location") != "/admin/passkeys?e=passkey" {
		t.Fatalf("неверный ответ: %s", r.Header().Get("Location"))
	}
	if r := c.post("/admin/passkeys", url.Values{"_csrf": {tok}, "name": {"Ключ <b>"}, "credential": {"good"}}, nil); r.Header().Get("Location") != "/admin/passkeys?ok=passkey_added" {
		t.Fatalf("добавление: %s", r.Header().Get("Location"))
	}
	if b := c.get("/admin/passkeys").Body.String(); !strings.Contains(b, "Ключ &lt;b&gt;") || !strings.Contains(b, "/admin/passkeys/1/revoke") {
		t.Fatal("список")
	}
	if r := c.post("/admin/passkeys/2/revoke", url.Values{"_csrf": {tok}, "code": {"654321"}}, nil); r.Code != http.StatusNotFound {
		t.Fatalf("чужой ключ: %d", r.Code)
	}
	if r := c.post("/admin/passkeys/1/revoke", url.Values{"_csrf": {tok}, "code": {"111111"}}, nil); r.Header().Get("Location") != "/admin/passkeys?e=code" || len(fp.keys) != 1 {
		t.Fatalf("неверный код: %s", r.Header().Get("Location"))
	}
	if r := c.post("/admin/passkeys/1/revoke", url.Values{"code": {"654321"}}, nil); r.Code != http.StatusForbidden {
		t.Fatalf("без CSRF: %d", r.Code)
	}
	if r := c.post("/admin/passkeys/1/revoke", url.Values{"_csrf": {tok}, "code": {"654321"}}, nil); r.Header().Get("Location") != "/admin/passkeys?ok=passkey_revoked" || len(fp.keys) != 0 {
		t.Fatalf("отзыв: %s", r.Header().Get("Location"))
	}
	if r := c.post("/admin/passkeys/options", url.Values{"_csrf": {tok}, "code": {"000000"}}, nil); r.Code != http.StatusTooManyRequests || c.cookies[adminCookieSecure] != nil {
		t.Fatalf("лимит: %d", r.Code)
	}
}
