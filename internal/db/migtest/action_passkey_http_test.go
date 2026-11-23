package migtest

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"goanime/internal/auth"
	"goanime/internal/auth/webauthntest"
	"goanime/internal/catalog"
	"goanime/internal/db"
	"goanime/internal/flags"
	"goanime/internal/manage"
	"goanime/internal/server"
	"goanime/internal/viewer"
)

func actionPasskeyFlags(on bool) flags.File {
	return flags.File{CurrentLevel: "L1", Flags: map[string]flags.Flag{"admin_action_passkey_confirm": {Level: "L3", Default: on}}}
}

func TestActionPasskeyConfirmHTTP(t *testing.T) {
	e := newPKEnv(t, 100)
	e.enroll("owner")
	app := e.pk.DB.(*pgxpool.Pool)
	h, _ := auth.HashPassword("correct horse battery")
	var ownerID, modID, viewerID int64
	_ = e.owner.QueryRow(e.ctx, `SELECT id FROM admin_users WHERE username = 'owner'`).Scan(&ownerID)
	modID, err := db.New(app).CreateModerator(e.ctx, db.CreateModeratorParams{ActorID: ownerID, Username: "mod1", PasswordHash: h})
	if err != nil {
		t.Fatalf("модератор: %v", err)
	}
	if err := e.owner.QueryRow(e.ctx, `INSERT INTO viewer_users (email, password_hash, email_confirmed_at) VALUES ('v@example.com', $1, now()) RETURNING id`, h).Scan(&viewerID); err != nil {
		t.Fatalf("зритель: %v", err)
	}
	ms := manage.Service{DB: app}
	vs := viewer.Service{DB: app, Mail: &capture{}, BaseURL: pkOrigin, SyncMail: true}
	deps := func(on bool) server.Deps {
		return server.Deps{Pages: catalog.Service{Q: db.New(app)}, Admin: e.svc, AdminCatalog: ms, AdminStaff: ms,
			Viewers: vs, AdminViewers: vs, Passkeys: e.pk, Flags: actionPasskeyFlags(on), BaseURL: pkOrigin}
	}
	hOff := server.New(deps(false))
	hOn := server.New(deps(true))
	newB := func(h http.Handler) *browser { return &browser{t: t, h: h, cookies: map[string]*http.Cookie{}} }
	challenge := func(r *httptest.ResponseRecorder) string {
		t.Helper()
		var o webauthntest.Options
		if r.Code != 200 || json.Unmarshal(r.Body.Bytes(), &o) != nil || o.PublicKey.Challenge == "" {
			t.Fatalf("параметры: %d %s", r.Code, r.Body.String())
		}
		return o.PublicKey.Challenge
	}

	// Флаг выключен: блокировка по коду, как раньше.
	bOff := newB(hOff)
	if r := bOff.do(http.MethodPost, "/login", url.Values{"_csrf": {bOff.csrf("/login")}, "username": {"owner"}, "password": {"correct horse battery"}}); r.Code != http.StatusSeeOther {
		t.Fatalf("пароль: %d", r.Code)
	}
	if r := bOff.do(http.MethodPost, "/admin/totp", url.Values{"_csrf": {bOff.csrf("/admin/totp")}, "code": {e.code("owner")}}); r.Code != http.StatusSeeOther {
		t.Fatalf("код: %d", r.Code)
	}
	staff := bOff.do(http.MethodGet, "/admin/staff", nil).Body.String()
	if strings.Contains(staff, "data-action-passkey") {
		t.Fatal("форма ключа при выключенном флаге")
	}
	csrfOff := bOff.csrf("/admin/staff")
	if r := bOff.do(http.MethodPost, fmt.Sprintf("/admin/staff/%d/disable", modID), url.Values{"_csrf": {csrfOff}, "code": {e.code("owner")}}); r.Code != 200 || !strings.Contains(r.Body.String(), "Модератор заблокирован") {
		t.Fatalf("блокировка кодом: %d", r.Code)
	}
	if e.count(`SELECT count(*) FROM admin_users WHERE id = $1 AND disabled`, modID) != 1 {
		t.Fatal("модератор не заблокирован кодом")
	}
	if r := bOff.do(http.MethodPost, fmt.Sprintf("/admin/staff/%d/enable", modID), url.Values{"_csrf": {csrfOff}, "code": {e.code("owner")}}); r.Code != 200 {
		t.Fatalf("разблокировка кодом: %d", r.Code)
	}

	// Флаг включён, ключей нет: отказ с ссылкой, код не принимается.
	b := newB(hOn)
	b.cookies = bOff.cookies
	page := b.do(http.MethodGet, "/admin/staff", nil).Body.String()
	if !strings.Contains(page, "data-action-passkey") || !strings.Contains(page, "/static/passkey.js") || !strings.Contains(page, "/admin/passkeys") {
		t.Fatal("нет формы подтверждения ключом")
	}
	csrf := b.csrf("/admin/staff")
	if r := b.do(http.MethodPost, fmt.Sprintf("/admin/staff/%d/disable", modID), url.Values{"_csrf": {csrf}, "code": {e.code("owner")}}); r.Code != http.StatusForbidden || !strings.Contains(r.Body.String(), "Ключи доступа") {
		t.Fatalf("код при включённом флаге: %d", r.Code)
	}
	if e.count(`SELECT count(*) FROM admin_users WHERE id = $1 AND disabled`, modID) != 0 {
		t.Fatal("блокировка без ключа")
	}

	// Регистрация ключа (по-прежнему кодом) и успешное подтверждение.
	a := webauthntest.New()
	csrfPK := b.csrf("/admin/passkeys")
	ch := challenge(b.do(http.MethodPost, "/admin/passkeys/options", url.Values{"_csrf": {csrfPK}, "code": {e.code("owner")}}))
	if r := b.do(http.MethodPost, "/admin/passkeys", url.Values{"_csrf": {csrfPK}, "name": {"Ключ"}, "credential": {string(a.Create(ch, pkRP, pkOrigin))}}); r.Header().Get("Location") != "/admin/passkeys?ok=passkey_added" {
		t.Fatalf("добавление ключа: %d %s", r.Code, r.Header().Get("Location"))
	}

	params := `{"disabled":true}`
	opt := b.do(http.MethodPost, "/admin/action-passkey/options", url.Values{"_csrf": {csrf}, "action": {"staff.disable"}, "target_type": {"admin_user"}, "target_id": {fmt.Sprintf("%d", modID)}, "params": {params}})
	ch = challenge(opt)
	if opt.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("параметры кэшируются")
	}
	cred := string(a.Get(ch, pkRP, pkOrigin))
	// Чужое действие — отказ, исходный вызов не потребляется.
	if r := b.do(http.MethodPost, fmt.Sprintf("/admin/staff/%d/enable", modID), url.Values{"_csrf": {csrf}, "credential": {cred}}); r.Code != http.StatusForbidden {
		t.Fatalf("чужое действие: %d", r.Code)
	}
	if e.count(`SELECT count(*) FROM admin_users WHERE id = $1 AND disabled`, modID) != 0 {
		t.Fatal("изменение при чужой привязке")
	}
	// Исходный вызов ещё жив — успешная блокировка тем же ответом.
	if r := b.do(http.MethodPost, fmt.Sprintf("/admin/staff/%d/disable", modID), url.Values{"_csrf": {csrf}, "credential": {cred}}); r.Code != 200 || !strings.Contains(r.Body.String(), "Модератор заблокирован") {
		t.Fatalf("успех: %d %s", r.Code, r.Body.String())
	}
	if e.count(`SELECT count(*) FROM admin_users WHERE id = $1 AND disabled`, modID) != 1 {
		t.Fatal("модератор не заблокирован")
	}
	if e.count(`SELECT count(*) FROM admin_audit_log WHERE action = 'auth.action_passkey'`) < 1 || e.count(`SELECT count(*) FROM admin_audit_log WHERE action = 'staff.disable'`) < 1 {
		t.Fatal("нет журнала")
	}
	// Повтор того же ответа.
	if r := b.do(http.MethodPost, fmt.Sprintf("/admin/staff/%d/disable", modID), url.Values{"_csrf": {csrf}, "credential": {cred}}); r.Code != http.StatusForbidden {
		t.Fatalf("повтор: %d", r.Code)
	}

	// Зритель: новый вызов и блокировка.
	vcsrf := b.csrf("/admin/viewers")
	opt = b.do(http.MethodPost, "/admin/action-passkey/options", url.Values{"_csrf": {vcsrf}, "action": {"viewer.disable"}, "target_type": {"viewer_user"}, "target_id": {fmt.Sprintf("%d", viewerID)}, "params": {params}})
	ch = challenge(opt)
	if r := b.do(http.MethodPost, fmt.Sprintf("/admin/viewers/%d/disable", viewerID), url.Values{"_csrf": {vcsrf}, "credential": {string(a.Get(ch, pkRP, pkOrigin))}}); r.Code != http.StatusSeeOther || r.Header().Get("Location") != "/admin/viewers?ok=viewer_disabled" {
		t.Fatalf("зритель: %d %s", r.Code, r.Header().Get("Location"))
	}
	if e.count(`SELECT count(*) FROM viewer_users WHERE id = $1 AND disabled`, viewerID) != 1 {
		t.Fatal("зритель не заблокирован")
	}

	// Без CSRF options — 403; сессия жива.
	if r := b.do(http.MethodPost, "/admin/action-passkey/options", url.Values{"action": {"staff.enable"}, "target_type": {"admin_user"}, "target_id": {fmt.Sprintf("%d", modID)}, "params": {`{"disabled":false}`}}); r.Code != http.StatusForbidden {
		t.Fatalf("options без CSRF: %d", r.Code)
	}
	if r := b.do(http.MethodGet, "/admin", nil); r.Code != 200 {
		t.Fatalf("сессия: %d", r.Code)
	}
}
