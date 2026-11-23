package migtest

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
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

func TestSetStaffRoleAsAppRole(t *testing.T) {
	e := newPKEnv(t, 100)
	e.enroll("owner")
	e.enroll("second")
	app := e.pk.DB.(*pgxpool.Pool)
	h, err := auth.HashPassword("correct horse battery")
	if err != nil {
		t.Fatal(err)
	}
	var ownerID, secondID, modID int64
	_ = e.owner.QueryRow(e.ctx, `SELECT id FROM admin_users WHERE username = 'owner'`).Scan(&ownerID)
	_ = e.owner.QueryRow(e.ctx, `SELECT id FROM admin_users WHERE username = 'second'`).Scan(&secondID)
	modID, err = db.New(app).CreateModerator(e.ctx, db.CreateModeratorParams{ActorID: ownerID, Username: "mod1", PasswordHash: h})
	if err != nil {
		t.Fatalf("модератор: %v", err)
	}
	cap := &capture{}
	ms := manage.Service{DB: app, Mail: cap}
	actor := manage.Actor{ID: ownerID, Name: "owner", IP: "192.0.2.1"}

	// Назначение: moderator → admin, письмо, сессии отозваны, журнал.
	tok := e.password("second")
	mtok, err := e.svc.VerifyMFA(e.ctx, tok, e.code("second"))
	if err != nil {
		t.Fatal(err)
	}
	if err := ms.SetStaffRole(e.ctx, actor, modID, auth.RoleAdmin, "mod1@example.com"); err != nil {
		t.Fatalf("назначение: %v", err)
	}
	if e.count(`SELECT count(*) FROM admin_users WHERE id = $1 AND role = 'admin' AND NOT disabled`, modID) != 1 {
		t.Fatal("роль не admin")
	}
	if len(cap.msgs) != 1 || cap.msgs[0].To != "mod1@example.com" || cap.msgs[0].Subject == "" || !strings.Contains(cap.msgs[0].Text, "роль администратора") {
		t.Fatalf("письмо назначения: %+v", cap.msgs)
	}
	low := strings.ToLower(cap.msgs[0].Text)
	if strings.Contains(low, "http://") || strings.Contains(low, "https://") || strings.Contains(low, "?t=") || strings.Contains(low, "argon2") || strings.Contains(cap.msgs[0].HTML, "http") {
		t.Fatalf("письмо содержит секрет или ссылку: %q", cap.msgs[0].Text)
	}
	if e.count(`SELECT count(*) FROM admin_audit_log WHERE action = 'staff.grant_admin' AND object_id = $1`, modID) != 1 {
		t.Fatal("нет журнала назначения")
	}
	var det string
	_ = e.owner.QueryRow(e.ctx, `SELECT details::text FROM admin_audit_log WHERE action = 'staff.grant_admin' ORDER BY id DESC LIMIT 1`).Scan(&det)
	if strings.Contains(det, "mod1@example.com") || strings.Contains(det, "argon2") {
		t.Fatalf("адрес или секрет в журнале: %s", det)
	}

	// Повтор — отказ, письма нет.
	nMail := len(cap.msgs)
	if err := ms.SetStaffRole(e.ctx, actor, modID, auth.RoleAdmin, "mod1@example.com"); !errors.Is(err, manage.ErrNoChange) {
		t.Fatalf("повтор: %v", err)
	}
	if len(cap.msgs) != nMail {
		t.Fatal("письмо при отказе")
	}
	if e.count(`SELECT count(*) FROM admin_audit_log WHERE action = 'staff.grant_admin_denied' AND details->>'reason' = 'no_change'`) < 1 {
		t.Fatal("нет журнала отказа (no_change)")
	}

	// Снятие: admin → moderator, сессии цели отозваны.
	if err := ms.SetStaffRole(e.ctx, actor, secondID, auth.RoleModerator, "second@example.com"); err != nil {
		t.Fatalf("снятие: %v", err)
	}
	if e.count(`SELECT count(*) FROM admin_users WHERE id = $1 AND role = 'moderator'`, secondID) != 1 {
		t.Fatal("роль не moderator")
	}
	if _, err := e.svc.Session(e.ctx, mtok); !errors.Is(err, auth.ErrNoSession) {
		t.Fatalf("сессия после снятия роли: %v", err)
	}
	if len(cap.msgs) != 2 || !strings.Contains(cap.msgs[1].Text, "модератора") {
		t.Fatalf("письмо снятия: %+v", cap.msgs)
	}
	if e.count(`SELECT count(*) FROM admin_audit_log WHERE action = 'staff.revoke_admin' AND object_id = $1`, secondID) != 1 {
		t.Fatal("нет журнала снятия")
	}

	// Себя нельзя.
	if err := ms.SetStaffRole(e.ctx, actor, ownerID, auth.RoleModerator, "owner@example.com"); !errors.Is(err, manage.ErrOwnRole) {
		t.Fatalf("себя: %v", err)
	}

	// Назначение заблокированному модератору запрещено. Снятие с заблокированного admin — можно.
	if err := ms.SetModeratorDisabled(e.ctx, actor, secondID, true); err != nil {
		t.Fatal(err)
	}
	if err := ms.SetStaffRole(e.ctx, actor, secondID, auth.RoleAdmin, "second@example.com"); !errors.Is(err, manage.ErrDisabled) {
		t.Fatalf("заблокированный: %v", err)
	}
	// second уже moderator и disabled; сначала вернём admin через мигратора и заблокируем?
	// Сценарий снятия с заблокированного admin: повысим (нужно разблокировать), затем заблокировать как admin нельзя через SetModeratorDisabled.
	// Проверяем функцию напрямую: мигратор ставит role=admin и disabled, затем app-функция.
	if _, err := e.mig.Exec(e.ctx, `UPDATE admin_users SET role = 'admin', disabled = true WHERE id = $1`, secondID); err != nil {
		t.Fatal(err)
	}
	code, err := db.New(app).SetStaffRole(e.ctx, db.SetStaffRoleParams{ActorID: ownerID, ID: secondID, Role: auth.RoleModerator})
	if err != nil || code != "ok" {
		t.Fatalf("снятие с заблокированного admin: %s %v", code, err)
	}

	// Прямой UPDATE роли рантайму запрещён.
	if _, err := app.Exec(e.ctx, `UPDATE admin_users SET role = 'admin' WHERE id = $1`, modID); err == nil {
		t.Fatal("рантайм изменил role напрямую")
	}

	if err := (manage.Service{DB: app}).SetStaffRole(e.ctx, actor, modID, auth.RoleModerator, "x@example.com"); !errors.Is(err, manage.ErrMailOff) {
		t.Fatalf("без почты: %v", err)
	}
	if e.count(`SELECT count(*) FROM admin_users WHERE id = $1 AND role = 'admin'`, modID) != 1 {
		t.Fatal("роль изменилась без письма")
	}
}

func TestStaffRoleManagementHTTP(t *testing.T) {
	e := newPKEnv(t, 100)
	e.enroll("owner")
	app := e.pk.DB.(*pgxpool.Pool)
	hsh, err := auth.HashPassword("correct horse battery")
	if err != nil {
		t.Fatal(err)
	}
	var ownerID, modID int64
	_ = e.owner.QueryRow(e.ctx, `SELECT id FROM admin_users WHERE username = 'owner'`).Scan(&ownerID)
	modID, err = db.New(app).CreateModerator(e.ctx, db.CreateModeratorParams{ActorID: ownerID, Username: "mod1", PasswordHash: hsh})
	if err != nil {
		t.Fatal(err)
	}
	cap := &capture{}
	ms := manage.Service{DB: app, Mail: cap}
	vs := viewer.Service{DB: app, Mail: cap, BaseURL: pkOrigin, SyncMail: true}
	fl := flags.File{CurrentLevel: "L1", Flags: map[string]flags.Flag{"admin_role_management": {Level: "L3", Default: true}}}
	h := server.New(server.Deps{Pages: catalog.Service{Q: db.New(app)}, Admin: e.svc, AdminCatalog: ms, AdminStaff: ms,
		Viewers: vs, AdminViewers: vs, Passkeys: e.pk, Flags: fl, BaseURL: pkOrigin})
	b := &browser{t: t, h: h, cookies: map[string]*http.Cookie{}}
	if r := b.do(http.MethodPost, "/login", url.Values{"_csrf": {b.csrf("/login")}, "username": {"owner"}, "password": {"correct horse battery"}}); r.Code != http.StatusSeeOther {
		t.Fatalf("пароль: %d", r.Code)
	}
	if r := b.do(http.MethodPost, "/admin/totp", url.Values{"_csrf": {b.csrf("/admin/totp")}, "code": {e.code("owner")}}); r.Code != http.StatusSeeOther {
		t.Fatalf("код: %d", r.Code)
	}

	// Регистрация ключа и успешное назначение.
	a := webauthntest.New()
	csrfPK := b.csrf("/admin/passkeys")
	var o webauthntest.Options
	opt := b.do(http.MethodPost, "/admin/passkeys/options", url.Values{"_csrf": {csrfPK}, "code": {e.code("owner")}})
	if opt.Code != 200 || json.Unmarshal(opt.Body.Bytes(), &o) != nil {
		t.Fatalf("регистрация параметров: %d %s", opt.Code, opt.Body.String())
	}
	if r := b.do(http.MethodPost, "/admin/passkeys", url.Values{"_csrf": {csrfPK}, "name": {"Ключ"}, "credential": {string(a.Create(o.PublicKey.Challenge, pkRP, pkOrigin))}}); r.Header().Get("Location") != "/admin/passkeys?ok=passkey_added" {
		t.Fatalf("добавление ключа: %s", r.Header().Get("Location"))
	}

	page := b.do(http.MethodGet, "/admin/staff/roles", nil)
	if page.Code != 200 || !strings.Contains(page.Body.String(), "Назначить администратором") || !strings.Contains(page.Body.String(), "/static/passkey.js") {
		t.Fatalf("страница ролей: %d", page.Code)
	}
	csrf := b.csrf("/admin/staff/roles")
	opt = b.do(http.MethodPost, "/admin/action-passkey/options", url.Values{"_csrf": {csrf}, "action": {"staff.grant_admin"}, "target_type": {"admin_user"}, "target_id": {fmt.Sprintf("%d", modID)}, "params": {`{"role":"admin"}`}})
	if opt.Code != 200 || json.Unmarshal(opt.Body.Bytes(), &o) != nil || o.PublicKey.Challenge == "" {
		t.Fatalf("параметры ключа: %d %s", opt.Code, opt.Body.String())
	}
	cred := string(a.Get(o.PublicKey.Challenge, pkRP, pkOrigin))
	if r := b.do(http.MethodPost, fmt.Sprintf("/admin/staff/%d/grant-admin", modID), url.Values{"_csrf": {csrf}, "email": {"mod1@example.com"}, "credential": {cred}}); r.Code != 200 || !strings.Contains(r.Body.String(), "Роль администратора назначена") {
		t.Fatalf("HTTP назначение: %d %s", r.Code, r.Body.String())
	}
	if e.count(`SELECT count(*) FROM admin_users WHERE id = $1 AND role = 'admin'`, modID) != 1 {
		t.Fatal("роль не сменилась")
	}
	if len(cap.msgs) < 1 || cap.msgs[len(cap.msgs)-1].To != "mod1@example.com" {
		t.Fatalf("письма: %d", len(cap.msgs))
	}
}
