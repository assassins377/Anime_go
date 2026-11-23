package migtest

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"goanime/internal/auth/webauthntest"
	"goanime/internal/catalog"
	"goanime/internal/db"
	"goanime/internal/flags"
	"goanime/internal/manage"
	"goanime/internal/server"
)

// TestPasskeyRealStack — ключи доступа через HTTP на настоящем стеке (server.New + auth + goanime_app):
// добавление с кодом, вход по ключу вместо кода с ротацией cookie, отказы без новой сессии, CSRF/Origin,
// отзыв только своего ключа. Ответы ключа собирает программный аутентификатор (не браузер).
func TestPasskeyRealStack(t *testing.T) {
	e := newPKEnv(t, 100)
	e.enroll("owner")
	e.enroll("second")
	app := e.pk.DB
	h := server.New(server.Deps{Pages: catalog.Service{Q: db.New(app)}, Admin: e.svc, AdminCatalog: manage.Service{DB: app},
		Passkeys: e.pk, BaseURL: pkOrigin})
	newB := func() *browser { return &browser{t: t, h: h, cookies: map[string]*http.Cookie{}} }
	pass := func(b *browser, user string) {
		t.Helper()
		if r := b.do(http.MethodPost, "/login", url.Values{"_csrf": {b.csrf("/login")}, "username": {user}, "password": {"correct horse battery"}}); r.Code != http.StatusSeeOther {
			t.Fatalf("пароль: %d", r.Code)
		}
	}
	totp := func(b *browser, user string) {
		t.Helper()
		if r := b.do(http.MethodPost, "/admin/totp", url.Values{"_csrf": {b.csrf("/admin/totp")}, "code": {e.code(user)}}); r.Code != http.StatusSeeOther {
			t.Fatalf("код: %d", r.Code)
		}
	}
	cookie := func(b *browser) string { return b.cookies["hp_admin"].Value }
	challenge := func(r *httptest.ResponseRecorder) string {
		t.Helper()
		var o webauthntest.Options
		if r.Code != 200 || json.Unmarshal(r.Body.Bytes(), &o) != nil || o.PublicKey.Challenge == "" {
			t.Fatalf("параметры: %d %s", r.Code, r.Body.String())
		}
		if r.Header().Get("Cache-Control") != "no-store" {
			t.Fatal("параметры кэшируются")
		}
		return o.PublicKey.Challenge
	}

	// Добавление ключа: страница, код, параметры, ответ устройства.
	b := newB()
	pass(b, "owner")
	if body := b.do(http.MethodGet, "/admin/totp", nil).Body.String(); strings.Contains(body, "data-passkey-login") {
		t.Fatal("кнопка ключа без ключей")
	}
	totp(b, "owner")
	csrf := b.csrf("/admin/passkeys")
	if r := b.do(http.MethodPost, "/admin/passkeys/options", url.Values{"_csrf": {csrf}, "code": {"000000"}}); r.Code != http.StatusUnauthorized || strings.Contains(r.Body.String(), "challenge") {
		t.Fatalf("неверный код: %d", r.Code)
	}
	if r := b.do(http.MethodPost, "/admin/passkeys/options", url.Values{"code": {e.code("owner")}}); r.Code != http.StatusForbidden {
		t.Fatalf("без CSRF: %d", r.Code)
	}
	a := webauthntest.New()
	ch := challenge(b.do(http.MethodPost, "/admin/passkeys/options", url.Values{"_csrf": {csrf}, "code": {e.code("owner")}}))
	if r := b.do(http.MethodPost, "/admin/passkeys", url.Values{"_csrf": {csrf}, "name": {"Телефон"}, "credential": {string(a.Create(ch, pkRP, pkOrigin))}}); r.Header().Get("Location") != "/admin/passkeys?ok=passkey_added" {
		t.Fatalf("добавление: %d %s", r.Code, r.Header().Get("Location"))
	}
	page := b.do(http.MethodGet, "/admin/passkeys", nil).Body.String()
	if !strings.Contains(page, "Телефон") || !strings.Contains(page, "/static/passkey.js") {
		t.Fatal("ключ не в списке")
	}
	var kid int64
	_ = e.owner.QueryRow(e.ctx, `SELECT id FROM admin_webauthn_credentials`).Scan(&kid)

	// Вход: пароль → ключ вместо кода.
	b2 := newB()
	pass(b2, "owner")
	if body := b2.do(http.MethodGet, "/admin/totp", nil).Body.String(); !strings.Contains(body, "data-passkey-login") || !strings.Contains(body, `name="code"`) {
		t.Fatal("нет кнопки ключа или поля кода")
	}
	csrf2 := b2.csrf("/admin/totp")
	pre := cookie(b2)
	// Отказ: ответ с чужого Origin — 401, сессия та же и не повышена.
	ch = challenge(b2.do(http.MethodPost, "/admin/passkey/options", url.Values{"_csrf": {csrf2}}))
	r := b2.do(http.MethodPost, "/admin/passkey", url.Values{"_csrf": {csrf2}, "credential": {string(a.Get(ch, pkRP, "https://evil.example.com"))}})
	if r.Code != http.StatusUnauthorized || cookie(b2) != pre {
		t.Fatalf("чужой Origin: %d", r.Code)
	}
	if r := b2.do(http.MethodGet, "/admin", nil); r.Header().Get("Location") != "/admin/totp" {
		t.Fatal("после отказа доступ к админке")
	}
	// Без CSRF и с чужим Origin заголовка — 403 до проверки.
	ch = challenge(b2.do(http.MethodPost, "/admin/passkey/options", url.Values{"_csrf": {csrf2}}))
	good := string(a.Get(ch, pkRP, pkOrigin))
	if r := b2.do(http.MethodPost, "/admin/passkey", url.Values{"credential": {good}}); r.Code != http.StatusForbidden {
		t.Fatalf("без CSRF: %d", r.Code)
	}
	req := httptest.NewRequest(http.MethodPost, "/admin/passkey", strings.NewReader(url.Values{"_csrf": {csrf2}, "credential": {good}}.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Origin", "https://evil.example.com")
	server.Adult(req)
	for _, c := range b2.cookies {
		req.AddCookie(c)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusForbidden {
		t.Fatalf("чужой Origin заголовка: %d", w.Code)
	}
	// Успех: новый токен, прежний отозван.
	if r := b2.do(http.MethodPost, "/admin/passkey", url.Values{"_csrf": {csrf2}, "credential": {good}}); r.Code != http.StatusSeeOther || r.Header().Get("Location") != "/admin" || cookie(b2) == pre {
		t.Fatalf("вход по ключу: %d %s", r.Code, r.Header().Get("Location"))
	}
	if r := b2.do(http.MethodGet, "/admin", nil); r.Code != 200 {
		t.Fatalf("админка после ключа: %d", r.Code)
	}
	if e.count(`SELECT count(*) FROM admin_audit_log WHERE action = 'auth.mfa_passkey'`) != 1 {
		t.Fatal("нет записи журнала о входе по ключу")
	}
	// Повтор того же ответа в новой сессии — отказ.
	b3 := newB()
	pass(b3, "owner")
	if r := b3.do(http.MethodPost, "/admin/passkey", url.Values{"_csrf": {b3.csrf("/admin/totp")}, "credential": {good}}); r.Code != http.StatusUnauthorized {
		t.Fatalf("повтор: %d", r.Code)
	}

	// Отзыв: чужой — 404 без изменений, свой — с кодом.
	bs := newB()
	pass(bs, "second")
	totp(bs, "second")
	if r := bs.do(http.MethodPost, fmt.Sprintf("/admin/passkeys/%d/revoke", kid), url.Values{"_csrf": {bs.csrf("/admin/passkeys")}, "code": {e.code("second")}}); r.Code != http.StatusNotFound {
		t.Fatalf("чужой ключ: %d", r.Code)
	}
	if r := b.do(http.MethodPost, fmt.Sprintf("/admin/passkeys/%d/revoke", kid), url.Values{"_csrf": {csrf}, "code": {"000000"}}); r.Header().Get("Location") != "/admin/passkeys?e=code" {
		t.Fatalf("неверный код: %s", r.Header().Get("Location"))
	}
	if e.count(`SELECT count(*) FROM admin_webauthn_credentials`) != 1 {
		t.Fatal("ключ удалён без права")
	}
	if r := b.do(http.MethodPost, fmt.Sprintf("/admin/passkeys/%d/revoke", kid), url.Values{"_csrf": {csrf}, "code": {e.code("owner")}}); r.Header().Get("Location") != "/admin/passkeys?ok=passkey_revoked" {
		t.Fatalf("отзыв: %s", r.Header().Get("Location"))
	}
	if e.count(`SELECT count(*) FROM admin_webauthn_credentials`) != 0 || e.count(`SELECT count(*) FROM admin_audit_log WHERE action = 'auth.passkey_revoke'`) != 1 {
		t.Fatal("отзыв или журнал")
	}
}

func passkeyLoginFlags() flags.File {
	return flags.File{CurrentLevel: "L1", Flags: map[string]flags.Flag{"admin_passkey_login": {Level: "L3", Default: true}}}
}

// TestPasskeyDiscoverLoginHTTP — кнопка на /login, usernameless вход, затем TOTP; флаг выключен — 404.
func TestPasskeyDiscoverLoginHTTP(t *testing.T) {
	e := newPKEnv(t, 100)
	mtok := e.enroll("owner")
	a := webauthntest.New()
	a.Handle = e.handle("owner")
	e.register(mtok, "owner", a)
	app := e.pk.DB
	h := server.New(server.Deps{Pages: catalog.Service{Q: db.New(app)}, Admin: e.svc, AdminCatalog: manage.Service{DB: app},
		Passkeys: e.pk, Flags: passkeyLoginFlags(), BaseURL: pkOrigin})
	b := &browser{t: t, h: h, cookies: map[string]*http.Cookie{}}

	page := b.do(http.MethodGet, "/login", nil).Body.String()
	if !strings.Contains(page, "Войти по ключу") || !strings.Contains(page, "data-passkey-discover") || !strings.Contains(page, "/static/passkey.js") {
		t.Fatal("нет кнопки входа по ключу")
	}
	if !strings.Contains(page, `action="/login"`) || !strings.Contains(page, `name="password"`) {
		t.Fatal("форма пароля пропала")
	}

	csrf := b.csrf("/login")
	if r := b.do(http.MethodPost, "/login/passkey/options", url.Values{"code": {"x"}}); r.Code != http.StatusForbidden {
		t.Fatalf("без CSRF: %d", r.Code)
	}
	r := b.do(http.MethodPost, "/login/passkey/options", url.Values{"_csrf": {csrf}})
	var o webauthntest.Options
	if r.Code != 200 || json.Unmarshal(r.Body.Bytes(), &o) != nil || o.PublicKey.Challenge == "" {
		t.Fatalf("параметры: %d %s", r.Code, r.Body.String())
	}
	if r.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("параметры кэшируются")
	}
	if b.cookies["hp_admin_pk"] == nil {
		t.Fatal("нет cookie вызова")
	}

	// Отказ: чужой Origin в ответе ключа — то же сообщение, что у пароля, без сессии.
	bad := string(a.Get(o.PublicKey.Challenge, pkRP, "https://evil.example.com"))
	fail := b.do(http.MethodPost, "/login/passkey", url.Values{"_csrf": {csrf}, "credential": {bad}})
	if fail.Code != http.StatusUnauthorized || !strings.Contains(fail.Body.String(), "Неверное имя пользователя или пароль.") {
		t.Fatalf("отказ: %d %s", fail.Code, fail.Body.String())
	}
	if b.cookies["hp_admin"] != nil {
		t.Fatal("сессия после отказа")
	}

	// Вызов уже потреблён — новый.
	r = b.do(http.MethodPost, "/login/passkey/options", url.Values{"_csrf": {b.csrf("/login")}})
	if r.Code != 200 || json.Unmarshal(r.Body.Bytes(), &o) != nil {
		t.Fatalf("повторные параметры: %d", r.Code)
	}
	good := string(a.Get(o.PublicKey.Challenge, pkRP, pkOrigin))
	ok := b.do(http.MethodPost, "/login/passkey", url.Values{"_csrf": {b.csrf("/login")}, "credential": {good}})
	if ok.Code != http.StatusSeeOther || ok.Header().Get("Location") != "/admin" {
		t.Fatalf("вход: %d %s", ok.Code, ok.Header().Get("Location"))
	}
	if b.cookies["hp_admin"] == nil {
		t.Fatal("нет сессии после ключа")
	}
	if b.cookies["hp_admin_pk"] != nil {
		t.Fatal("cookie вызова не снята")
	}
	if loc := b.do(http.MethodGet, "/admin", nil).Header().Get("Location"); loc != "/admin/totp" {
		t.Fatalf("после ключа ждали TOTP, %s", loc)
	}
	if e.count(`SELECT count(*) FROM admin_audit_log WHERE action = 'auth.login_passkey'`) != 1 {
		t.Fatal("нет записи журнала")
	}
	if r := b.do(http.MethodPost, "/admin/totp", url.Values{"_csrf": {b.csrf("/admin/totp")}, "code": {e.code("owner")}}); r.Code != http.StatusSeeOther {
		t.Fatalf("TOTP: %d", r.Code)
	}
	if r := b.do(http.MethodGet, "/admin", nil); r.Code != 200 {
		t.Fatalf("админка после TOTP: %d", r.Code)
	}

	// Флаг выключен: маршрутов нет, кнопки нет.
	off := server.New(server.Deps{Pages: catalog.Service{Q: db.New(app)}, Admin: e.svc, AdminCatalog: manage.Service{DB: app},
		Passkeys: e.pk, BaseURL: pkOrigin})
	b2 := &browser{t: t, h: off, cookies: map[string]*http.Cookie{}}
	body := b2.do(http.MethodGet, "/login", nil).Body.String()
	if strings.Contains(body, "Войти по ключу") || strings.Contains(body, "data-passkey-discover") {
		t.Fatal("кнопка при выключенном флаге")
	}
	if r := b2.do(http.MethodPost, "/login/passkey/options", url.Values{"_csrf": {b2.csrf("/login")}}); r.Code != http.StatusNotFound {
		t.Fatalf("options без флага: %d", r.Code)
	}
}
