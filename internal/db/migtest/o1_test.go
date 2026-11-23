package migtest

// L3 O1 (ADR 0027): обязательный ключ доступа, первый ключ по коду из CLI, резервный вход по коду,
// passkey-reset и роль Moderator — на настоящей БД под goanime_app / goanime_migrator / goanime_worker.

import (
	"encoding/base32"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"goanime/internal/auth"
	"goanime/internal/auth/webauthntest"
	"goanime/internal/catalog"
	"goanime/internal/db"
	"goanime/internal/manage"
	"goanime/internal/server"
	"goanime/internal/viewer"
)

// issue — то же, что bin/admin passkey-enroll, под ролью-мигратором: прежние коды отзываются, новый на 15 минут.
func (e *pkEnv) issue(user string) string {
	e.t.Helper()
	q := db.New(e.mig)
	u, err := q.GetAdminUserRole(e.ctx, user)
	if err != nil {
		e.t.Fatal(err)
	}
	if _, err := q.RevokeAdminEnrollments(e.ctx, u.ID); err != nil {
		e.t.Fatal(err)
	}
	code, hash, err := auth.NewEnrollCode()
	if err != nil {
		e.t.Fatal(err)
	}
	if _, err := q.InsertAdminEnrollment(e.ctx, db.InsertAdminEnrollmentParams{UserID: u.ID, CodeHash: hash, TtlSecs: auth.EnrollTTL.Seconds()}); err != nil {
		e.t.Fatal(err)
	}
	return code
}

// require — включить APP_ADMIN_PASSKEY_REQUIRED (сервис и ключи пересобираются с новой политикой).
func (e *pkEnv) require() {
	e.t.Helper()
	e.svc.Policy.PasskeyRequired = true
	pk, err := auth.NewPasskeys(e.svc, e.pk.DB, auth.PasskeyConfig{RPID: pkRP, Origins: []string{pkOrigin}})
	if err != nil {
		e.t.Fatal(err)
	}
	e.pk = pk
}

// enrollByCode — регистрация ключа по коду программным аутентификатором.
func (e *pkEnv) enrollByCode(code string, a *webauthntest.Authenticator) error {
	opts, err := e.pk.EnrollOptions(e.ctx, code)
	if err != nil {
		return err
	}
	o, _ := webauthntest.ParseOptions(opts)
	_, err = e.pk.EnrollComplete(e.ctx, code, "Ключ", a.Create(o.PublicKey.Challenge, pkRP, pkOrigin), auth.Actor{IP: "192.0.2.1"})
	return err
}

func (e *pkEnv) method(tok string) string {
	e.t.Helper()
	var m *string
	if err := e.owner.QueryRow(e.ctx, `SELECT auth_method FROM admin_sessions WHERE token_hash = $1`, auth.HashToken(tok)).Scan(&m); err != nil {
		e.t.Fatal(err)
	}
	if m == nil {
		return ""
	}
	return *m
}

func denied(t *testing.T, pool *pgxpool.Pool, role string, stmts ...string) {
	t.Helper()
	for _, sql := range stmts {
		tx, err := pool.Begin(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		_, err = tx.Exec(t.Context(), sql)
		_ = tx.Rollback(t.Context())
		if err == nil {
			t.Errorf("под %s выполнилось запрещённое: %s", role, sql)
		} else if !strings.Contains(err.Error(), "42501") && !strings.Contains(err.Error(), "permission denied") {
			t.Errorf("%s: ожидалась ошибка прав, получено %v", sql, err)
		}
	}
}

// TestO1Privileges — права 00023: роль не меняется рантаймом, модератора создаёт только функция
// и только от имени действующего admin; коды регистрации рантайм лишь читает и помечает использованными.
func TestO1Privileges(t *testing.T) {
	e := newPKEnv(t, 100)
	app := e.pk.DB.(*pgxpool.Pool)
	h, _ := auth.HashPassword("correct horse battery")
	var ownerID, modID int64
	_ = e.owner.QueryRow(e.ctx, `SELECT id FROM admin_users WHERE username = 'owner'`).Scan(&ownerID)
	if e.count(`SELECT count(*) FROM admin_users WHERE role = 'admin'`) != 2 {
		t.Fatal("существующие учётки не admin по умолчанию")
	}
	q := db.New(app)
	modID, err := q.CreateModerator(e.ctx, db.CreateModeratorParams{ActorID: ownerID, Username: "mod1", PasswordHash: h})
	if err != nil {
		t.Fatalf("создание модератора под %s: %v", appRole, err)
	}
	if e.count(`SELECT count(*) FROM admin_users WHERE id = $1 AND role = 'moderator'`, modID) != 1 {
		t.Fatal("роль не moderator")
	}
	// Автор — модератор, заблокированный admin, несуществующий: учётка не создаётся.
	_, _ = e.owner.Exec(e.ctx, `UPDATE admin_users SET disabled = true WHERE username = 'second'`)
	var secondID int64
	_ = e.owner.QueryRow(e.ctx, `SELECT id FROM admin_users WHERE username = 'second'`).Scan(&secondID)
	for _, actor := range []int64{modID, secondID, 999999} {
		if _, err := q.CreateModerator(e.ctx, db.CreateModeratorParams{ActorID: actor, Username: fmt.Sprintf("x%d", actor), PasswordHash: h}); err == nil {
			t.Errorf("автор %d создал модератора", actor)
		}
	}
	if _, err := q.CreateModerator(e.ctx, db.CreateModeratorParams{ActorID: ownerID, Username: "mod1", PasswordHash: h}); err == nil {
		t.Fatal("повтор имени принят")
	}
	denied(t, app, appRole,
		`INSERT INTO admin_users (username, password_hash, role) VALUES ('evil', '$argon2id$x', 'admin')`,
		`UPDATE admin_users SET role = 'admin'`,
		`UPDATE admin_sessions SET auth_method = 'passkey'`,
		`INSERT INTO admin_passkey_enrollments (user_id, code_hash, expires_at) VALUES (1, decode(repeat('00', 32), 'hex'), now() + interval '1 minute')`,
		`UPDATE admin_passkey_enrollments SET expires_at = now() + interval '1 day'`,
		`UPDATE admin_passkey_enrollments SET revoked_at = NULL`,
		`DELETE FROM admin_passkey_enrollments`,
	)
	worker, err := pgxpool.New(e.ctx, asRole(t, e.owner.Config().ConnString(), workerRole))
	if err != nil {
		t.Fatal(err)
	}
	defer worker.Close()
	denied(t, worker, workerRole, `SELECT 1 FROM admin_passkey_enrollments`,
		fmt.Sprintf(`SELECT admin_create_moderator(%d, 'w1', '$argon2id$x')`, ownerID))
	// Срок кода — не больше 15 минут (CHECK), даже для мигратора.
	if _, err := e.mig.Exec(e.ctx, `INSERT INTO admin_passkey_enrollments (user_id, code_hash, expires_at) VALUES ($1, decode(repeat('01', 32), 'hex'), now() + interval '16 minutes')`, ownerID); err == nil {
		t.Fatal("код на 16 минут принят")
	}
}

// TestEnrollByCodeAsAppRole — первый ключ по коду: только своя учётка, одноразовость (в том числе
// параллельно), срок, отзыв прежнего кода, журнал без кода, отзыв сессий, лимит по адресу.
func TestEnrollByCodeAsAppRole(t *testing.T) {
	e := newPKEnv(t, 100)
	mtok := e.enroll("owner")
	e.require()
	a := webauthntest.New()

	for _, bad := range []string{"", "123456", strings.Repeat("A", 32), "AAAA-BBBB"} {
		if _, err := e.pk.EnrollCheck(e.ctx, bad); !errors.Is(err, auth.ErrEnrollCode) {
			t.Errorf("%q: %v", bad, err)
		}
	}
	old := e.issue("owner")
	code := e.issue("owner")
	if _, err := e.pk.EnrollCheck(e.ctx, old); !errors.Is(err, auth.ErrEnrollCode) {
		t.Fatal("прежний код не отозван новым")
	}
	u, err := e.pk.EnrollCheck(e.ctx, strings.ToLower(code))
	if err != nil || u.Username != "owner" || time.Until(u.Expires) > auth.EnrollTTL || time.Until(u.Expires) < auth.EnrollTTL-time.Minute {
		t.Fatalf("проверка кода: %+v %v", u, err)
	}
	if e.count(`SELECT count(*) FROM admin_passkey_enrollments WHERE code_hash = convert_to($1, 'UTF8')`, code) != 0 {
		t.Fatal("код хранится открыто")
	}
	// Код не даёт сессии админки.
	if _, err := e.svc.Session(e.ctx, code); !errors.Is(err, auth.ErrNoSession) {
		t.Fatal("код принят как сессия")
	}
	// Вызов кода нельзя использовать с другим кодом (вызов привязан к коду).
	other := webauthntest.New()
	opts, err := e.pk.EnrollOptions(e.ctx, code)
	if err != nil {
		t.Fatal(err)
	}
	o, _ := webauthntest.ParseOptions(opts)
	if _, err := e.pk.EnrollComplete(e.ctx, code, "Ключ", other.Create(o.PublicKey.Challenge, pkRP, "https://evil.example.com"), auth.Actor{}); !errors.Is(err, auth.ErrInvalid) {
		t.Fatalf("чужой Origin: %v", err)
	}
	if e.count(`SELECT count(*) FROM admin_webauthn_credentials`) != 0 {
		t.Fatal("ключ сохранён при отказе")
	}
	// Параллельно: два ответа на один вызов — успех ровно один.
	opts, _ = e.pk.EnrollOptions(e.ctx, code)
	o, _ = webauthntest.ParseOptions(opts)
	body := a.Create(o.PublicKey.Challenge, pkRP, pkOrigin)
	var wg sync.WaitGroup
	var mu sync.Mutex
	ok := 0
	for range 6 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := e.pk.EnrollComplete(e.ctx, code, "Телефон", body, auth.Actor{IP: "192.0.2.9"}); err == nil {
				mu.Lock()
				ok++
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	if ok != 1 || e.count(`SELECT count(*) FROM admin_webauthn_credentials`) != 1 {
		t.Fatalf("параллельная регистрация: успехов %d", ok)
	}
	// Повтор кода — отказ; сессии учётки отозваны; журнал без кода и ключевого материала.
	if err := e.enrollByCode(code, webauthntest.New()); !errors.Is(err, auth.ErrEnrollCode) {
		t.Fatalf("повтор кода: %v", err)
	}
	if _, err := e.svc.Session(e.ctx, mtok); !errors.Is(err, auth.ErrNoSession) {
		t.Fatal("сессии учётки не отозваны после регистрации")
	}
	var det, actor string
	if err := e.owner.QueryRow(e.ctx, `SELECT details::text, actor FROM admin_audit_log WHERE action = 'auth.passkey_enroll'`).Scan(&det, &actor); err != nil || actor != "owner" {
		t.Fatalf("журнал: %v %q", err, actor)
	}
	norm, _ := auth.NormalizeEnrollCode(code)
	if strings.Contains(det, norm) || strings.Contains(det, "Телефон") || !strings.Contains(det, "sessions_revoked") {
		t.Fatalf("журнал: %s", det)
	}
	// Истёкший код.
	code2 := e.issue("second")
	_, _ = e.owner.Exec(e.ctx, `UPDATE admin_passkey_enrollments SET created_at = now() - interval '20 minutes', expires_at = now() - interval '5 minutes' WHERE used_at IS NULL AND revoked_at IS NULL`)
	if _, err := e.pk.EnrollOptions(e.ctx, code2); !errors.Is(err, auth.ErrEnrollCode) {
		t.Fatalf("истёкший код: %v", err)
	}
	// Заблокированная учётка.
	code3 := e.issue("second")
	_, _ = e.owner.Exec(e.ctx, `UPDATE admin_users SET disabled = true WHERE username = 'second'`)
	if _, err := e.pk.EnrollCheck(e.ctx, code3); !errors.Is(err, auth.ErrEnrollCode) {
		t.Fatalf("код заблокированной учётки: %v", err)
	}
	// Лимит по адресу: EnrollIPLimit запросов за окно, дальше 429.
	for i := range auth.EnrollIPLimit {
		if err := e.pk.EnrollGuard(e.ctx, "198.51.100.7"); err != nil {
			t.Fatalf("запрос %d: %v", i+1, err)
		}
	}
	if err := e.pk.EnrollGuard(e.ctx, "198.51.100.7"); !errors.Is(err, auth.ErrThrottled) {
		t.Fatalf("лимит: %v", err)
	}
	if err := e.pk.EnrollGuard(e.ctx, "198.51.100.8"); err != nil {
		t.Fatalf("другой адрес: %v", err)
	}
}

// TestPasskeyRequiredAsAppRole — при обязательном ключе: учётка с ключом — только ключ (код, код
// восстановления — отказ), auth_method=passkey; без ключа — резерв по коду (короткая сессия, пометка,
// журнал); первый ключ — не из сессии, а по коду; последний ключ не удаляется; passkey-reset.
func TestPasskeyRequiredAsAppRole(t *testing.T) {
	e := newPKEnv(t, 100)
	e.enroll("owner")
	e.enroll("second")
	e.require()
	a := webauthntest.New()

	// Без ключа: резерв по коду — пометка и срок 1 ч.
	pre := e.password("second")
	mt, err := e.svc.VerifyMFA(e.ctx, pre, e.code("second"))
	if err != nil {
		t.Fatal(err)
	}
	if e.method(mt) != auth.MethodTOTPFallback {
		t.Fatalf("способ: %q", e.method(mt))
	}
	var exp time.Time
	_ = e.owner.QueryRow(e.ctx, `SELECT expires_at FROM admin_sessions WHERE token_hash = $1`, auth.HashToken(mt)).Scan(&exp)
	if d := exp.Sub(*e.clk); d < time.Hour-time.Second || d > time.Hour+time.Second { // часы сервиса — тестовые
		t.Fatalf("срок резервной сессии: %v", d)
	}
	// Первый ключ из такой сессии не добавляется (и код не расходуется).
	c := e.code("second")
	if _, err := e.pk.RegisterOptions(e.ctx, mt, c); !errors.Is(err, auth.ErrEnrollCodeRequired) {
		t.Fatalf("первый ключ из сессии: %v", err)
	}
	if err := e.svc.Reauth(e.ctx, mt, c); err != nil {
		t.Fatalf("код израсходован отказом: %v", err)
	}

	// Ключ по коду → вход только ключом.
	if err := e.enrollByCode(e.issue("owner"), a); err != nil {
		t.Fatal(err)
	}
	tok := e.password("owner")
	if _, err := e.svc.VerifyMFA(e.ctx, tok, e.code("owner")); !errors.Is(err, auth.ErrPasskeyOnly) {
		t.Fatalf("код при ключе: %v", err)
	}
	ptok, err := e.pk.Login(e.ctx, tok, a.Get(e.loginOpts(tok), pkRP, pkOrigin))
	if err != nil {
		t.Fatal(err)
	}
	if e.method(ptok) != auth.MethodPasskey {
		t.Fatalf("способ: %q", e.method(ptok))
	}
	// Второй ключ — из сессии ключа с повторным кодом; последний ключ не удаляется.
	id2 := e.register(ptok, "owner", webauthntest.New())
	if err := e.pk.Revoke(e.ctx, ptok, e.code("owner"), id2, auth.Actor{}); err != nil {
		t.Fatalf("удаление второго ключа: %v", err)
	}
	var id1 int64
	_ = e.owner.QueryRow(e.ctx, `SELECT id FROM admin_webauthn_credentials`).Scan(&id1)
	c = e.code("owner")
	if err := e.pk.Revoke(e.ctx, ptok, c, id1, auth.Actor{}); !errors.Is(err, auth.ErrLastPasskey) {
		t.Fatalf("удаление последнего ключа: %v", err)
	}
	if e.count(`SELECT count(*) FROM admin_webauthn_credentials`) != 1 {
		t.Fatal("последний ключ удалён")
	}

	// passkey-reset (мигратор): ключи, вызовы, коды и сессии; затем снова резерв по коду и первый ключ по коду.
	q := db.New(e.mig)
	u, _ := q.GetAdminUserRole(e.ctx, "owner")
	pending := e.issue("owner")
	_ = e.loginOpts(e.password("owner"))
	if n, err := q.DeleteAdminPasskeysByUser(e.ctx, u.ID); err != nil || n != 1 {
		t.Fatalf("ключи: %d %v", n, err)
	}
	if _, err := q.DeleteWebAuthnChallengesByUser(e.ctx, pgtype.Int8{Int64: u.ID, Valid: true}); err != nil {
		t.Fatal(err)
	}
	if n, err := q.RevokeAdminEnrollments(e.ctx, u.ID); err != nil || n != 1 {
		t.Fatalf("коды: %d %v", n, err)
	}
	if _, err := q.RevokeAdminUserSessions(e.ctx, "owner"); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.Session(e.ctx, ptok); !errors.Is(err, auth.ErrNoSession) {
		t.Fatal("сессия после reset")
	}
	if _, err := e.pk.EnrollCheck(e.ctx, pending); !errors.Is(err, auth.ErrEnrollCode) {
		t.Fatal("код регистрации пережил reset")
	}
	if e.count(`SELECT count(*) FROM admin_webauthn_challenges WHERE user_id = $1`, u.ID) != 0 {
		t.Fatal("вызовы остались")
	}
	tok = e.password("owner")
	if mt, err := e.svc.VerifyMFA(e.ctx, tok, e.code("owner")); err != nil || e.method(mt) != auth.MethodTOTPFallback {
		t.Fatalf("после reset — резерв по коду: %v", err)
	}
	if err := e.enrollByCode(e.issue("owner"), webauthntest.New()); err != nil {
		t.Fatalf("первый ключ после reset: %v", err)
	}
}

var (
	staffPwRe = regexp.MustCompile(`class="invite-link"><code>([A-Za-z0-9_-]{24})</code>`)
	totpSecRe = regexp.MustCompile(`class="totp-secret"><code>([A-Z2-7 ]+)</code>`)
)

// TestModeratorRealStack — роль Moderator через HTTP на настоящем стеке: Admin создаёт модератора
// с повторным кодом (журнал), модератор входит и работает с каталогом, но каждый запрещённый маршрут
// (зрители, подтверждение прав, персонал) — 403 без изменений и без расхода кода; выключателей в
// админке нет. Также первый ключ по коду через /admin/enroll и вход «только ключом».
func TestModeratorRealStack(t *testing.T) {
	e := newPKEnv(t, 100)
	e.enroll("owner")
	e.require()
	app := e.pk.DB.(*pgxpool.Pool)
	ms := manage.Service{DB: app}
	vs := viewer.Service{DB: app, Mail: &capture{}, BaseURL: pkOrigin, SyncMail: true}
	h := server.New(server.Deps{Pages: catalog.Service{Q: db.New(app)}, Admin: e.svc, AdminCatalog: ms, AdminRights: ms, AdminMedia: ms,
		Viewers: vs, AdminViewers: vs, AdminStaff: ms, Passkeys: e.pk, Enroll: e.pk, PasskeyRequired: true, BaseURL: pkOrigin})
	newB := func() *browser { return &browser{t: t, h: h, cookies: map[string]*http.Cookie{}} }
	// Admin: резерв по коду (ключа нет) — сессия помечена, журнал auth.mfa_fallback.
	ab := newB()
	ab.do(http.MethodPost, "/login", url.Values{"_csrf": {ab.csrf("/login")}, "username": {"owner"}, "password": {"correct horse battery"}})
	if r := ab.do(http.MethodPost, "/admin/totp", url.Values{"_csrf": {ab.csrf("/admin/totp")}, "code": {e.code("owner")}}); r.Code != http.StatusSeeOther {
		t.Fatalf("код admin: %d", r.Code)
	}
	if e.count(`SELECT count(*) FROM admin_audit_log WHERE action = 'auth.mfa_fallback' AND details->>'auth_method' = 'totp_fallback'`) != 1 {
		t.Fatal("нет записи журнала о резервном входе")
	}
	page := ab.do(http.MethodGet, "/admin", nil).Body.String()
	if !strings.Contains(page, `href="/admin/staff"`) || !strings.Contains(page, `href="/admin/viewers"`) {
		t.Fatal("admin: нет пунктов «Персонал» и «Зрители»")
	}
	// Создание модератора: без кода и с неверным кодом — нет учётки; с кодом — пароль один раз и журнал.
	if r := ab.do(http.MethodPost, "/admin/staff", url.Values{"_csrf": {ab.csrf("/admin/staff")}, "username": {"mod1"}}); r.Header().Get("Location") != "/admin/staff?e=code" {
		t.Fatalf("без кода: %d %s", r.Code, r.Header().Get("Location"))
	}
	if r := ab.do(http.MethodPost, "/admin/staff", url.Values{"username": {"mod1"}, "code": {e.code("owner")}}); r.Code != http.StatusForbidden {
		t.Fatalf("без CSRF: %d", r.Code)
	}
	if e.count(`SELECT count(*) FROM admin_users WHERE username = 'mod1'`) != 0 {
		t.Fatal("учётка создана без кода")
	}
	r := ab.do(http.MethodPost, "/admin/staff", url.Values{"_csrf": {ab.csrf("/admin/staff")}, "username": {"Mod1"}, "code": {e.code("owner")}})
	m := staffPwRe.FindStringSubmatch(r.Body.String())
	if r.Code != http.StatusOK || m == nil {
		t.Fatalf("создание: %d", r.Code)
	}
	modPw := m[1]
	if r.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("страница с паролем кэшируется")
	}
	if e.count(`SELECT count(*) FROM admin_users WHERE username = 'mod1' AND role = 'moderator'`) != 1 {
		t.Fatal("модератор не создан")
	}
	var det string
	_ = e.owner.QueryRow(e.ctx, `SELECT details::text FROM admin_audit_log WHERE action = 'staff.create_moderator'`).Scan(&det)
	if !strings.Contains(det, `"mod1"`) || strings.Contains(det, modPw) || strings.Contains(det, "argon2") {
		t.Fatalf("журнал создания: %s", det)
	}
	if r := ab.do(http.MethodPost, "/admin/staff", url.Values{"_csrf": {ab.csrf("/admin/staff")}, "username": {"mod1"}, "code": {e.code("owner")}}); r.Code != http.StatusConflict {
		t.Fatalf("повтор имени: %d", r.Code)
	}

	// Модератор: пароль из страницы → обязательная настройка кода → резервная сессия.
	mb := newB()
	if r := mb.do(http.MethodPost, "/login", url.Values{"_csrf": {mb.csrf("/login")}, "username": {"mod1"}, "password": {modPw}}); r.Code != http.StatusSeeOther {
		t.Fatalf("вход модератора: %d", r.Code)
	}
	sm := totpSecRe.FindStringSubmatch(mb.do(http.MethodGet, "/admin/totp/setup", nil).Body.String())
	if sm == nil {
		t.Fatal("нет секрета настройки")
	}
	var err error
	if e.secret["mod1"], err = base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(strings.ReplaceAll(sm[1], " ", "")); err != nil {
		t.Fatal(err)
	}
	if r := mb.do(http.MethodPost, "/admin/totp/setup", url.Values{"_csrf": {mb.csrf("/admin/totp/setup")}, "code": {e.code("mod1")}}); r.Code != http.StatusOK {
		t.Fatalf("настройка кода модератора: %d", r.Code)
	}
	if r := mb.do(http.MethodGet, "/admin", nil); r.Code != http.StatusOK || strings.Contains(r.Body.String(), `href="/admin/viewers"`) || strings.Contains(r.Body.String(), `href="/admin/staff"`) {
		t.Fatalf("модератор /admin: %d или пункты Admin в меню", r.Code)
	}
	for _, p := range []string{"/admin/audit", "/admin/media", "/admin/genres", "/admin/passkeys"} {
		if r := mb.do(http.MethodGet, p, nil); r.Code != http.StatusOK {
			t.Errorf("модератор %s: %d", p, r.Code)
		}
	}

	// Данные для проверок прав: тайтл, запись прав pending, зритель-приглашение.
	actor := manage.Actor{ID: 1, Name: "owner"}
	aid, err := ms.CreateAnime(e.ctx, actor, manage.AnimeInput{Slug: "o1-test", Title: "O1", Kind: "tv", Year: "2020", AgeRating: "18+", ReleaseStatus: "completed"})
	if err != nil {
		t.Fatal(err)
	}
	rin := manage.RightsInput{Basis: "own", Holder: "Студия", ContractRef: "Д-1", Territories: "WW", Uses: []string{"stream"}, ValidFrom: "2026-01-01", State: "pending"}
	rid, err := ms.CreateRights(e.ctx, actor, aid, rin)
	if err != nil {
		t.Fatal(err)
	}
	inv, err := vs.CreateInvite(e.ctx, viewer.Actor{ID: 1, Name: "owner"}, "viewer@example.com")
	if err != nil {
		t.Fatal(err)
	}
	var inviteID int64
	_ = e.owner.QueryRow(e.ctx, `SELECT id FROM viewer_invites`).Scan(&inviteID)
	_ = inv
	snapshot := func() string {
		var s string
		_ = e.owner.QueryRow(e.ctx, `SELECT (SELECT count(*) FROM viewer_invites)::text || '|' || (SELECT count(*) FROM viewer_invites WHERE revoked_at IS NOT NULL)::text
			|| '|' || (SELECT count(*) FROM content_rights WHERE state = 'approved')::text || '|' || (SELECT count(*) FROM content_rights)::text
			|| '|' || (SELECT count(*) FROM admin_users)::text`).Scan(&s)
		return s
	}
	before := snapshot()

	// Каждый запрещённый маршрут — 403 (код из формы не расходуется: проверка роли до reauth).
	csrfM := mb.csrf("/admin")
	code := e.code("mod1")
	forbidden := []struct{ method, path string }{
		{http.MethodGet, "/admin/viewers"},
		{http.MethodPost, "/admin/viewers/invites"},
		{http.MethodPost, fmt.Sprintf("/admin/viewers/invites/%d/revoke", inviteID)},
		{http.MethodPost, "/admin/viewers/1/disable"},
		{http.MethodPost, "/admin/viewers/1/enable"},
		{http.MethodPost, "/admin/viewers/1/sessions/revoke"},
		{http.MethodPost, fmt.Sprintf("/admin/rights/%d/approve", rid)},
		{http.MethodGet, "/admin/staff"},
		{http.MethodPost, "/admin/staff"},
	}
	for _, f := range forbidden {
		var v url.Values
		if f.method == http.MethodPost {
			v = url.Values{"_csrf": {csrfM}, "code": {code}, "email": {"evil@example.com"}, "username": {"evil1"}, "anime": {fmt.Sprint(aid)}}
		}
		if r := mb.do(f.method, f.path, v); r.Code != http.StatusForbidden {
			t.Errorf("модератор %s %s: %d, ожидалось 403", f.method, f.path, r.Code)
		}
	}
	// Запись прав сразу «подтверждено» — тоже подтверждение: 403; «ожидает» — можно.
	approved := url.Values{"_csrf": {csrfM}, "code": {code}, "basis": {"own"}, "holder": {"X"}, "contract_ref": {"Д-2"}, "territories": {"WW"},
		"uses": {"stream"}, "valid_from": {"2026-01-01"}, "state": {"approved"}}
	if r := mb.do(http.MethodPost, fmt.Sprintf("/admin/anime/%d/rights", aid), approved); r.Code != http.StatusForbidden {
		t.Errorf("модератор: запись прав approved: %d", r.Code)
	}
	if got := snapshot(); got != before {
		t.Fatalf("запрещённые запросы изменили данные: %s → %s", before, got)
	}
	if err := e.svc.Reauth(e.ctx, mb.cookies["hp_admin"].Value, code); err != nil {
		t.Fatalf("код модератора израсходован отказом: %v", err)
	}
	rp := mb.do(http.MethodGet, fmt.Sprintf("/admin/anime/%d/rights", aid), nil).Body.String()
	if strings.Contains(rp, fmt.Sprintf("/admin/rights/%d/approve", rid)) || strings.Contains(rp, `value="approved"`) {
		t.Fatal("модератору показано подтверждение прав")
	}
	pending := approved
	pending.Set("state", "pending")
	pending.Set("contract_ref", "Д-3")
	pending.Del("code")
	if r := mb.do(http.MethodPost, fmt.Sprintf("/admin/anime/%d/rights", aid), pending); r.Code != http.StatusSeeOther {
		t.Fatalf("модератор: запись прав pending: %d", r.Code)
	}
	if r := mb.do(http.MethodPost, fmt.Sprintf("/admin/rights/%d/reject", rid), url.Values{"_csrf": {csrfM}, "reason": {"нет договора"}}); r.Code != http.StatusSeeOther {
		t.Fatalf("модератор: отклонение: %d", r.Code)
	}
	// Admin может подтвердить (контроль: 403 выше — из-за роли, а не маршрута).
	rid2, _ := ms.CreateRights(e.ctx, actor, aid, manage.RightsInput{Basis: "own", Holder: "Y", ContractRef: "Д-4", Territories: "WW", Uses: []string{"stream"}, ValidFrom: "2026-01-01", State: "pending"})
	if r := ab.do(http.MethodPost, fmt.Sprintf("/admin/rights/%d/approve", rid2), url.Values{"_csrf": {ab.csrf("/admin")}, "code": {e.code("owner")}, "anime": {fmt.Sprint(aid)}}); r.Code != http.StatusSeeOther {
		t.Fatalf("admin approve: %d", r.Code)
	}
	if r := ab.do(http.MethodGet, "/admin/viewers", nil); r.Code != http.StatusOK {
		t.Fatalf("admin /admin/viewers: %d", r.Code)
	}
	// Выключателей в админке нет ни для кого (APP_PLAYBACK/APP_PUBLICATION/MEDIA_* — только окружение сервера).
	killRe := regexp.MustCompile(`(?i)kill|switch|playback|publication|processing|uploads`)
	for _, rt := range h.Router().Routes() {
		if strings.HasPrefix(rt.Path, "/admin") && killRe.MatchString(rt.Path) {
			t.Errorf("в админке появился маршрут выключателя %s %s: добавьте auth.CapKillSwitch в adminRouteCaps", rt.Method, rt.Path)
		}
	}

	// Первый ключ модератора по коду через /admin/enroll, затем вход только ключом.
	eb := newB()
	if r := eb.do(http.MethodPost, "/admin/enroll", url.Values{"code": {"x"}}); r.Code != http.StatusForbidden {
		t.Fatalf("без CSRF: %d", r.Code)
	}
	if r := eb.do(http.MethodPost, "/admin/enroll", url.Values{"_csrf": {eb.csrf("/admin/enroll")}, "code": {strings.Repeat("A", 32)}}); r.Code != http.StatusUnauthorized {
		t.Fatalf("неверный код: %d", r.Code)
	}
	if r := eb.do(http.MethodGet, "/admin/enroll/key", nil); r.Header().Get("Location") != "/admin/enroll" {
		t.Fatalf("страница ключа без кода: %d", r.Code)
	}
	ecode := e.issue("mod1")
	if r := eb.do(http.MethodPost, "/admin/enroll", url.Values{"_csrf": {eb.csrf("/admin/enroll")}, "code": {ecode}}); r.Code != http.StatusSeeOther || r.Header().Get("Location") != "/admin/enroll/key" {
		t.Fatalf("код: %d %s", r.Code, r.Header().Get("Location"))
	}
	ck := eb.cookies["hp_enroll"]
	if ck == nil || !ck.HttpOnly || ck.Path != "/admin/enroll" || ck.SameSite != http.SameSiteStrictMode {
		t.Fatalf("cookie кода: %+v", ck)
	}
	if r := eb.do(http.MethodGet, "/admin", nil); r.Header().Get("Location") != "/login" {
		t.Fatal("код дал доступ к админке")
	}
	kp := eb.do(http.MethodGet, "/admin/enroll/key", nil)
	if kp.Code != http.StatusOK || !strings.Contains(kp.Body.String(), "mod1") || !strings.Contains(kp.Body.String(), `data-options="/admin/enroll/options"`) {
		t.Fatalf("страница ключа: %d", kp.Code)
	}
	or := eb.do(http.MethodPost, "/admin/enroll/options", url.Values{"_csrf": {eb.csrf("/admin/enroll/key")}})
	o, err := webauthntest.ParseOptions(or.Body.Bytes())
	if or.Code != http.StatusOK || err != nil || or.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("параметры: %d %v", or.Code, err)
	}
	ma := webauthntest.New()
	done := eb.do(http.MethodPost, "/admin/enroll/key", url.Values{"_csrf": {eb.csrf("/admin/enroll/key")}, "name": {"Ноутбук"}, "credential": {string(ma.Create(o.PublicKey.Challenge, pkRP, pkOrigin))}})
	if done.Code != http.StatusOK || !strings.Contains(done.Body.String(), "добавлен") || eb.cookies["hp_enroll"] != nil {
		t.Fatalf("регистрация: %d", done.Code)
	}
	if r := mb.do(http.MethodGet, "/admin", nil); r.Header().Get("Location") != "/login" {
		t.Fatal("сессия модератора не отозвана после регистрации ключа")
	}
	mb2 := newB()
	mb2.do(http.MethodPost, "/login", url.Values{"_csrf": {mb2.csrf("/login")}, "username": {"mod1"}, "password": {modPw}})
	vp := mb2.do(http.MethodGet, "/admin/totp", nil).Body.String()
	if strings.Contains(vp, `action="/admin/totp"`) || !strings.Contains(vp, "data-passkey-login") {
		t.Fatal("страница входа модератора с ключом: есть форма кода или нет кнопки ключа")
	}
	if r := mb2.do(http.MethodPost, "/admin/totp", url.Values{"_csrf": {mb2.csrf("/admin/totp")}, "code": {e.code("mod1")}}); r.Code != http.StatusForbidden {
		t.Fatalf("код при ключе: %d", r.Code)
	}
	csrf2 := mb2.csrf("/admin/totp")
	lo := mb2.do(http.MethodPost, "/admin/passkey/options", url.Values{"_csrf": {csrf2}})
	lop, _ := webauthntest.ParseOptions(lo.Body.Bytes())
	if r := mb2.do(http.MethodPost, "/admin/passkey", url.Values{"_csrf": {csrf2}, "credential": {string(ma.Get(lop.PublicKey.Challenge, pkRP, pkOrigin))}}); r.Header().Get("Location") != "/admin" {
		t.Fatalf("вход ключом: %d", r.Code)
	}
	if r := mb2.do(http.MethodGet, "/admin/staff", nil); r.Code != http.StatusForbidden {
		t.Fatalf("модератор после ключа /admin/staff: %d", r.Code)
	}
	if e.count(`SELECT count(*) FROM admin_audit_log WHERE action = 'auth.mfa_passkey' AND actor = 'mod1' AND details->>'auth_method' = 'passkey'`) != 1 {
		t.Fatal("журнал входа ключом")
	}
	// Повтор кода регистрации после использования — отказ.
	eb2 := newB()
	if r := eb2.do(http.MethodPost, "/admin/enroll", url.Values{"_csrf": {eb2.csrf("/admin/enroll")}, "code": {ecode}}); r.Code != http.StatusUnauthorized {
		t.Fatalf("повтор кода: %d", r.Code)
	}
}
