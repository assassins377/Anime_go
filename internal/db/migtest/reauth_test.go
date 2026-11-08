package migtest

import (
	"context"
	"crypto/rand"
	"encoding/base32"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	dbfiles "goanime/db"
	"goanime/internal/auth"
	"goanime/internal/catalog"
	"goanime/internal/db"
	"goanime/internal/manage"
	"goanime/internal/server"
	"goanime/internal/viewer"
)

// TestCriticalActionsReauthRealStack — ADR 0021 на настоящем стеке (server.New + БД под goanime_app):
// приглашение, блокировка/разблокировка зрителя, подтверждение прав и запись прав сразу «подтверждено»
// требуют повторного кода TOTP; без кода, с неверным и с уже использованным кодом — ни изменения, ни журнала.
func TestCriticalActionsReauthRealStack(t *testing.T) {
	ctx := context.Background()
	u := migratedAsOwner(t)
	pool := func(role string) *pgxpool.Pool {
		x := u
		if role != "" {
			x = asRole(t, u, role)
		}
		p, err := pgxpool.New(ctx, x)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(p.Close)
		return p
	}
	owner, mig, app := pool(""), pool(migratorRole), pool(appRole)
	if _, err := mig.Exec(ctx, dbfiles.Seed); err != nil {
		t.Fatal(err)
	}
	ph, err := auth.HashPassword("correct horse battery")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.New(mig).CreateAdminUser(ctx, db.CreateAdminUserParams{Username: "owner", PasswordHash: ph}); err != nil {
		t.Fatal(err)
	}
	key := make([]byte, 32)
	_, _ = rand.Read(key)
	box, _ := auth.NewBox(key)
	// Часы сервиса: каждый новый код — следующий 30-секундный шаг (иначе сработала бы защита от повтора).
	clk := time.Now()
	authSvc := auth.Service{Q: db.New(app), Box: box, Now: func() time.Time { return clk }}
	tok, err := authSvc.Login(ctx, "owner", "correct horse battery", "192.0.2.1")
	if err != nil {
		t.Fatal(err)
	}
	en, err := authSvc.BeginEnroll(ctx, tok)
	if err != nil {
		t.Fatal(err)
	}
	sec, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(strings.ReplaceAll(en.Secret, " ", ""))
	if err != nil {
		t.Fatal(err)
	}
	next := func() string {
		clk = clk.Add(30 * time.Second)
		return auth.TOTPCode(sec, auth.TOTPStep(clk))
	}
	if _, _, err := authSvc.CompleteEnroll(ctx, tok, next()); err != nil {
		t.Fatal(err)
	}

	mailer := &capture{}
	vs := viewer.Service{DB: app, Mail: mailer, BaseURL: "http://example.com", SyncMail: true}
	ms := manage.Service{DB: app}
	h := server.New(server.Deps{DB: app, Pages: catalog.Service{Q: db.New(app)}, Admin: authSvc, AdminCatalog: ms, AdminRights: ms, AdminMedia: ms,
		Viewers: vs, AdminViewers: vs, BaseURL: "http://example.com"})
	b := &browser{t: t, h: h, cookies: map[string]*http.Cookie{}}
	if r := b.do(http.MethodPost, "/login", url.Values{"_csrf": {b.csrf("/login")}, "username": {"owner"}, "password": {"correct horse battery"}}); r.Code != http.StatusSeeOther {
		t.Fatalf("вход: %d", r.Code)
	}
	if r := b.do(http.MethodPost, "/admin/totp", url.Values{"_csrf": {b.csrf("/admin/totp")}, "code": {next()}}); r.Code != http.StatusSeeOther {
		t.Fatalf("второй фактор: %d", r.Code)
	}
	csrf := b.csrf("/admin/viewers")
	count := func(q string, args ...any) (n int) {
		if err := owner.QueryRow(ctx, q, args...).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	audit := func() int { return count(`SELECT count(*) FROM admin_audit_log`) }
	wantCodeFail := func(name, path string, form url.Values, back string) {
		t.Helper()
		before := audit()
		form.Set("_csrf", csrf)
		r := b.do(http.MethodPost, path, form)
		if r.Code != http.StatusSeeOther || r.Header().Get("Location") != back+"?e=code" {
			t.Fatalf("%s: %d %s", name, r.Code, r.Header().Get("Location"))
		}
		if audit() != before {
			t.Fatalf("%s: запись в журнал при отказе", name)
		}
	}

	// 1. Приглашение.
	wantCodeFail("приглашение без кода", "/admin/viewers/invites", url.Values{"email": {"v@example.com"}}, "/admin/viewers")
	wantCodeFail("приглашение с неверным кодом", "/admin/viewers/invites", url.Values{"email": {"v@example.com"}, "code": {"12345"}}, "/admin/viewers")
	if count(`SELECT count(*) FROM viewer_invites`) != 0 || len(mailer.msgs) != 0 {
		t.Fatal("приглашение создано или письмо ушло без кода")
	}
	used := next()
	if r := b.do(http.MethodPost, "/admin/viewers/invites", url.Values{"_csrf": {csrf}, "email": {"v@example.com"}, "code": {used}}); r.Code != http.StatusOK {
		t.Fatalf("приглашение: %d", r.Code)
	}
	if count(`SELECT count(*) FROM viewer_invites`) != 1 || count(`SELECT count(*) FROM admin_audit_log WHERE action = 'viewer.invite'`) != 1 {
		t.Fatal("приглашение или журнал")
	}
	// Повтор того же кода (перехваченная форма) — отказ.
	wantCodeFail("повтор кода", "/admin/viewers/invites", url.Values{"email": {"w@example.com"}, "code": {used}}, "/admin/viewers")

	// 2. Блокировка и разблокировка.
	if _, err := vs.Register(ctx, mailer.last(t, "invite"), "password of v example", "192.0.2.1"); err != nil {
		t.Fatal(err)
	}
	var vid int64
	if err := owner.QueryRow(ctx, `SELECT id FROM viewer_users WHERE email = 'v@example.com'`).Scan(&vid); err != nil {
		t.Fatal(err)
	}
	disabled := func() (d bool) {
		if err := owner.QueryRow(ctx, `SELECT disabled FROM viewer_users WHERE id = $1`, vid).Scan(&d); err != nil {
			t.Fatal(err)
		}
		return d
	}
	wantCodeFail("блокировка без кода", fmt.Sprintf("/admin/viewers/%d/disable", vid), url.Values{}, "/admin/viewers")
	if disabled() {
		t.Fatal("заблокирован без кода")
	}
	if r := b.do(http.MethodPost, fmt.Sprintf("/admin/viewers/%d/disable", vid), url.Values{"_csrf": {csrf}, "code": {next()}}); r.Header().Get("Location") != "/admin/viewers?ok=viewer_disabled" || !disabled() {
		t.Fatalf("блокировка: %s", r.Header().Get("Location"))
	}
	wantCodeFail("разблокировка без кода", fmt.Sprintf("/admin/viewers/%d/enable", vid), url.Values{}, "/admin/viewers")
	if !disabled() {
		t.Fatal("разблокирован без кода")
	}
	if r := b.do(http.MethodPost, fmt.Sprintf("/admin/viewers/%d/enable", vid), url.Values{"_csrf": {csrf}, "code": {next()}}); r.Header().Get("Location") != "/admin/viewers?ok=viewer_enabled" || disabled() {
		t.Fatalf("разблокировка: %s", r.Header().Get("Location"))
	}

	// 3. Права: запись «ожидает» — без кода; подтверждение и запись сразу «подтверждено» — только с кодом.
	var aid int64
	if err := owner.QueryRow(ctx, `SELECT id FROM anime ORDER BY id LIMIT 1`).Scan(&aid); err != nil {
		t.Fatal(err)
	}
	rpath := fmt.Sprintf("/admin/anime/%d/rights", aid)
	form := func(state string) url.Values {
		return url.Values{"basis": {"own"}, "holder": {"Владелец"}, "contract_ref": {"исходники"}, "territories": {"WW"}, "uses": {"stream"},
			"valid_from": {"2020-01-01"}, "state": {state}}
	}
	rights := func(state string) int {
		return count(`SELECT count(*) FROM content_rights WHERE anime_id = $1 AND state = $2`, aid, state)
	}
	wantCodeFail("запись «подтверждено» без кода", rpath, form("approved"), rpath)
	if rights("approved") != 0 {
		t.Fatal("подтверждённая запись создана без кода")
	}
	pf := form("pending")
	pf.Set("_csrf", csrf)
	if r := b.do(http.MethodPost, rpath, pf); r.Header().Get("Location") != rpath+"?ok=rights_created" || rights("pending") != 1 {
		t.Fatalf("запись «ожидает»: %s", r.Header().Get("Location"))
	}
	var rid int64
	if err := owner.QueryRow(ctx, `SELECT id FROM content_rights WHERE anime_id = $1`, aid).Scan(&rid); err != nil {
		t.Fatal(err)
	}
	wantCodeFail("подтверждение без кода", fmt.Sprintf("/admin/rights/%d/approve", rid), url.Values{"anime": {fmt.Sprint(aid)}}, rpath)
	if rights("pending") != 1 {
		t.Fatal("подтверждено без кода")
	}
	if r := b.do(http.MethodPost, fmt.Sprintf("/admin/rights/%d/approve", rid), url.Values{"_csrf": {csrf}, "anime": {fmt.Sprint(aid)}, "code": {next()}}); r.Header().Get("Location") != rpath+"?ok=rights_approve" || rights("approved") != 1 {
		t.Fatalf("подтверждение: %s", r.Header().Get("Location"))
	}
	af := form("approved")
	af.Set("_csrf", csrf)
	af.Set("code", next())
	if r := b.do(http.MethodPost, rpath, af); r.Header().Get("Location") != rpath+"?ok=rights_created" || rights("approved") != 2 {
		t.Fatalf("запись «подтверждено» с кодом: %s", r.Header().Get("Location"))
	}
	// Без CSRF и с чужим Origin — отказ до проверки кода.
	if r := b.do(http.MethodPost, fmt.Sprintf("/admin/viewers/%d/disable", vid), url.Values{"code": {next()}}); r.Code != http.StatusForbidden || disabled() {
		t.Fatalf("без CSRF: %d", r.Code)
	}
}
