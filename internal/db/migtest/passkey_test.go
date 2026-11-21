package migtest

import (
	"context"
	"crypto/rand"
	"encoding/base32"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"goanime/internal/auth"
	"goanime/internal/auth/webauthntest"
	"goanime/internal/db"
)

const (
	pkRP     = "admin.example.com"
	pkOrigin = "https://admin.example.com"
)

type pkEnv struct {
	t      *testing.T
	ctx    context.Context
	owner  *pgxpool.Pool
	mig    *pgxpool.Pool // роль-мигратор (bin/admin)
	svc    auth.Service
	pk     *auth.Passkeys
	clk    *time.Time
	secret map[string][]byte
}

func newPKEnv(t *testing.T, limit int) *pkEnv {
	t.Helper()
	ctx := context.Background()
	u := migratedAsOwner(t)
	owner, err := pgxpool.New(ctx, u)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(owner.Close)
	mig, err := pgxpool.New(ctx, asRole(t, u, migratorRole))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(mig.Close)
	app, err := pgxpool.New(ctx, asRole(t, u, appRole))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(app.Close)
	h, err := auth.HashPassword("correct horse battery")
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"owner", "second"} {
		if _, err := db.New(mig).CreateAdminUser(ctx, db.CreateAdminUserParams{Username: name, PasswordHash: h}); err != nil {
			t.Fatal(err)
		}
	}
	key := make([]byte, 32)
	_, _ = rand.Read(key)
	box, _ := auth.NewBox(key)
	clk := time.Now()
	e := &pkEnv{t: t, ctx: ctx, owner: owner, mig: mig, clk: &clk, secret: map[string][]byte{}}
	e.svc = auth.Service{Q: db.New(app), Box: box, Now: func() time.Time { return *e.clk }, Policy: auth.Policy{MFALimit: limit, IPLimit: 1000, UserLimit: 1000}}
	if e.pk, err = auth.NewPasskeys(e.svc, app, auth.PasskeyConfig{RPID: pkRP, Origins: []string{pkOrigin}}); err != nil {
		t.Fatal(err)
	}
	return e
}

// code — следующий шаг TOTP (каждый код — новый шаг, иначе сработала бы защита от повтора).
func (e *pkEnv) code(user string) string {
	*e.clk = e.clk.Add(30 * time.Second)
	return auth.TOTPCode(e.secret[user], auth.TOTPStep(*e.clk))
}

// enroll — вход по паролю и включение TOTP; возвращает повышенную сессию.
func (e *pkEnv) enroll(user string) string {
	e.t.Helper()
	tok, err := e.svc.Login(e.ctx, user, "correct horse battery", "192.0.2.1")
	if err != nil {
		e.t.Fatal(err)
	}
	en, err := e.svc.BeginEnroll(e.ctx, tok)
	if err != nil {
		e.t.Fatal(err)
	}
	if e.secret[user], err = base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(strings.ReplaceAll(en.Secret, " ", "")); err != nil {
		e.t.Fatal(err)
	}
	mtok, _, err := e.svc.CompleteEnroll(e.ctx, tok, e.code(user))
	if err != nil {
		e.t.Fatal(err)
	}
	return mtok
}

// password — новая сессия после пароля (до второго фактора).
func (e *pkEnv) password(user string) string {
	e.t.Helper()
	tok, err := e.svc.Login(e.ctx, user, "correct horse battery", "192.0.2.1")
	if err != nil {
		e.t.Fatal(err)
	}
	return tok
}

func (e *pkEnv) count(q string, args ...any) (n int) {
	e.t.Helper()
	if err := e.owner.QueryRow(e.ctx, q, args...).Scan(&n); err != nil {
		e.t.Fatal(err)
	}
	return n
}

func (e *pkEnv) register(mtok, user string, a *webauthntest.Authenticator) int64 {
	e.t.Helper()
	opts, err := e.pk.RegisterOptions(e.ctx, mtok, e.code(user))
	if err != nil {
		e.t.Fatal(err)
	}
	o, _ := webauthntest.ParseOptions(opts)
	id, err := e.pk.Register(e.ctx, mtok, "Ключ", a.Create(o.PublicKey.Challenge, pkRP, pkOrigin), auth.Actor{IP: "192.0.2.1"})
	if err != nil {
		e.t.Fatal(err)
	}
	return id
}

func (e *pkEnv) loginOpts(tok string) string {
	e.t.Helper()
	opts, err := e.pk.LoginOptions(e.ctx, tok)
	if err != nil {
		e.t.Fatal(err)
	}
	o, _ := webauthntest.ParseOptions(opts)
	if o.PublicKey.RPID != pkRP {
		e.t.Fatalf("rpId %q", o.PublicKey.RPID)
	}
	return o.PublicKey.Challenge
}

func (e *pkEnv) notElevated(tok, name string) {
	e.t.Helper()
	if s, err := e.svc.Session(e.ctx, tok); err == nil && s.MFA {
		e.t.Fatalf("%s: сессия повышена", name)
	}
}

// TestPasskeyRegistrationAsAppRole — регистрация под goanime_app: только повышенная сессия и свежий код
// TOTP, одноразовый вызов, проверка Origin/RP ID/UV, журнал без данных ключа, предел.
func TestPasskeyRegistrationAsAppRole(t *testing.T) {
	e := newPKEnv(t, 100)
	mtok := e.enroll("owner")
	pre := e.password("owner")
	a := webauthntest.New()
	audit := func() int { return e.count(`SELECT count(*) FROM admin_audit_log WHERE action LIKE 'auth.passkey%'`) }

	// Без кода, неверный код, сессия без второго фактора — вызова нет.
	if _, err := e.pk.RegisterOptions(e.ctx, mtok, ""); !errors.Is(err, auth.ErrInvalid) {
		t.Fatalf("без кода: %v", err)
	}
	if _, err := e.pk.RegisterOptions(e.ctx, mtok, "000000"); !errors.Is(err, auth.ErrInvalid) {
		t.Fatalf("неверный код: %v", err)
	}
	if _, err := e.pk.RegisterOptions(e.ctx, pre, e.code("owner")); !errors.Is(err, auth.ErrMFAState) {
		t.Fatalf("без второго фактора: %v", err)
	}
	if _, err := e.pk.RegisterOptions(e.ctx, "", e.code("owner")); !errors.Is(err, auth.ErrNoSession) {
		t.Fatalf("без сессии: %v", err)
	}
	if e.count(`SELECT count(*) FROM admin_webauthn_challenges`) != 0 {
		t.Fatal("вызов создан без проверки")
	}
	// Ответ без вызова — отказ.
	if _, err := e.pk.Register(e.ctx, mtok, "Ключ", a.Create("AAAA", pkRP, pkOrigin), auth.Actor{}); !errors.Is(err, auth.ErrInvalid) {
		t.Fatalf("без вызова: %v", err)
	}
	bad := []struct {
		name string
		body func(ch string) []byte
	}{
		{"чужой Origin", func(ch string) []byte { return a.Create(ch, pkRP, "https://evil.example.com") }},
		{"Origin http", func(ch string) []byte { return a.Create(ch, pkRP, "http://admin.example.com") }},
		{"чужой RP ID", func(ch string) []byte { return a.Create(ch, "evil.example.com", pkOrigin) }},
		{"без UV", func(ch string) []byte {
			x := *a
			x.Flags = webauthntest.UP
			return x.Create(ch, pkRP, pkOrigin)
		}},
		{"чужой вызов", func(string) []byte {
			return a.Create(base64.RawURLEncoding.EncodeToString(make([]byte, 32)), pkRP, pkOrigin)
		}},
		{"мусор", func(string) []byte { return []byte(`{"id":"x"}`) }},
		{"слишком большой", func(string) []byte { return make([]byte, auth.PasskeyBodyMax+1) }},
	}
	for _, b := range bad {
		opts, err := e.pk.RegisterOptions(e.ctx, mtok, e.code("owner"))
		if err != nil {
			t.Fatal(err)
		}
		o, _ := webauthntest.ParseOptions(opts)
		if o.PublicKey.User.ID == "" || strings.Contains(o.PublicKey.User.ID, "owner") {
			t.Fatal("user.id должен быть случайным идентификатором")
		}
		if _, err := e.pk.Register(e.ctx, mtok, "Ключ", b.body(o.PublicKey.Challenge), auth.Actor{}); !errors.Is(err, auth.ErrInvalid) {
			t.Fatalf("%s: %v", b.name, err)
		}
		// Вызов израсходован: правильный ответ на него уже не принимается.
		if _, err := e.pk.Register(e.ctx, mtok, "Ключ", a.Create(o.PublicKey.Challenge, pkRP, pkOrigin), auth.Actor{}); !errors.Is(err, auth.ErrInvalid) {
			t.Fatalf("%s: вызов не одноразовый: %v", b.name, err)
		}
	}
	if e.count(`SELECT count(*) FROM admin_webauthn_credentials`) != 0 || audit() != 0 {
		t.Fatal("ключ или журнал после отказов")
	}
	// Успех: ключ и запись журнала в одной транзакции; в журнале нет названия и credential ID.
	id := e.register(mtok, "owner", a)
	if e.count(`SELECT count(*) FROM admin_webauthn_credentials WHERE id = $1 AND name = 'Ключ'`, id) != 1 ||
		e.count(`SELECT count(*) FROM admin_audit_log WHERE action = 'auth.passkey_add' AND object_type = 'admin_passkey' AND object_id = $1 AND details = '{}'::jsonb`, id) != 1 {
		t.Fatal("ключ или журнал")
	}
	// Тот же ключ повторно (в том числе другой учёткой) — отказ.
	opts, _ := e.pk.RegisterOptions(e.ctx, mtok, e.code("owner"))
	o, _ := webauthntest.ParseOptions(opts)
	if _, err := e.pk.Register(e.ctx, mtok, "Снова", a.Create(o.PublicKey.Challenge, pkRP, pkOrigin), auth.Actor{}); !errors.Is(err, auth.ErrInvalid) {
		t.Fatalf("повторная регистрация: %v", err)
	}
	// Название обязательно; вызов «register» нельзя использовать для входа.
	if _, err := e.pk.Register(e.ctx, mtok, " ", nil, auth.Actor{}); !errors.Is(err, auth.ErrPasskeyName) {
		t.Fatalf("пустое название: %v", err)
	}
	// Предел ключей.
	for i := 1; i < auth.PasskeyMax; i++ {
		e.register(mtok, "owner", webauthntest.New())
	}
	if _, err := e.pk.RegisterOptions(e.ctx, mtok, e.code("owner")); !errors.Is(err, auth.ErrPasskeyLimit) {
		t.Fatalf("предел: %v", err)
	}
}

// TestPasskeyLoginAsAppRole — вход по ключу как второй фактор: только после пароля и при включённом
// TOTP; любая ошибка не выдаёт повышенную сессию; одноразовость, параллельность, чужие ключи, счётчики.
func TestPasskeyLoginAsAppRole(t *testing.T) {
	e := newPKEnv(t, 100)
	mtok := e.enroll("owner")
	m2 := e.enroll("second")
	a := webauthntest.New()
	a.Counter = 5
	e.register(mtok, "owner", a)
	other := webauthntest.New() // ключ второй учётки
	e.register(m2, "second", other)

	// Повышенная сессия не может «повышаться» ещё раз; без ключей вход по ключу недоступен.
	if _, err := e.pk.LoginOptions(e.ctx, mtok); !errors.Is(err, auth.ErrMFAState) {
		t.Fatalf("повышенная: %v", err)
	}
	tok := e.password("owner")
	bad := []struct {
		name string
		body func(ch string) []byte
	}{
		{"чужой Origin", func(ch string) []byte { return a.Get(ch, pkRP, "https://evil.example.com") }},
		{"поддомен не из списка", func(ch string) []byte { return a.Get(ch, pkRP, "https://x.admin.example.com") }},
		{"чужой RP ID", func(ch string) []byte { return a.Get(ch, "example.com", pkOrigin) }},
		{"без UV", func(ch string) []byte { return a.GetRaw(ch, pkRP, pkOrigin, webauthntest.UP, nil) }},
		{"без UP", func(ch string) []byte { return a.GetRaw(ch, pkRP, pkOrigin, webauthntest.UV, nil) }},
		{"подпись", func(ch string) []byte {
			return a.GetRaw(ch, pkRP, pkOrigin, a.Flags, func(ad, _ []byte) { ad[len(ad)-1] ^= 1 })
		}},
		{"чужой вызов", func(string) []byte {
			return a.Get(base64.RawURLEncoding.EncodeToString(make([]byte, 32)), pkRP, pkOrigin)
		}},
		{"ключ другой учётки", func(ch string) []byte { return other.Get(ch, pkRP, pkOrigin) }},
		{"незарегистрированный ключ", func(ch string) []byte { return webauthntest.New().Get(ch, pkRP, pkOrigin) }},
		{"чужой userHandle", func(ch string) []byte {
			x := *a
			x.Handle = make([]byte, 16)
			return x.Get(ch, pkRP, pkOrigin)
		}},
		{"мусор", func(string) []byte { return []byte("{") }},
		{"слишком большой", func(string) []byte { return make([]byte, auth.PasskeyBodyMax+1) }},
	}
	for _, b := range bad {
		ch := e.loginOpts(tok)
		if _, err := e.pk.Login(e.ctx, tok, b.body(ch)); !errors.Is(err, auth.ErrInvalid) {
			t.Fatalf("%s: %v", b.name, err)
		}
		e.notElevated(tok, b.name)
	}
	// Вызов другой сессии той же учётки не подходит.
	tok2 := e.password("owner")
	ch2 := e.loginOpts(tok2)
	if _, err := e.pk.Login(e.ctx, tok, a.Get(ch2, pkRP, pkOrigin)); !errors.Is(err, auth.ErrInvalid) {
		t.Fatalf("вызов другой сессии: %v", err)
	}
	// Истёкший вызов.
	ch := e.loginOpts(tok)
	*e.clk = e.clk.Add(auth.ChallengeTTL + time.Second)
	if _, err := e.pk.Login(e.ctx, tok, a.Get(ch, pkRP, pkOrigin)); !errors.Is(err, auth.ErrInvalid) {
		t.Fatalf("истёкший: %v", err)
	}
	e.notElevated(tok, "истёкший")
	// Успех: ротация токена, прежний отозван; повтор того же ответа — отказ.
	ch = e.loginOpts(tok)
	body := a.Get(ch, pkRP, pkOrigin)
	ntok, err := e.pk.Login(e.ctx, tok, body)
	if err != nil {
		t.Fatalf("вход по ключу: %v", err)
	}
	if s, err := e.svc.Session(e.ctx, ntok); err != nil || !s.MFA {
		t.Fatalf("повышенная сессия: %+v %v", s, err)
	}
	if _, err := e.svc.Session(e.ctx, tok); !errors.Is(err, auth.ErrNoSession) {
		t.Fatal("прежний токен не отозван")
	}
	if _, err := e.pk.Login(e.ctx, ntok, body); err == nil {
		t.Fatal("повтор принят")
	}
	// Интеграция с ADR 0021: сессия, повышенная ключом, для критичного действия всё равно требует свежий код TOTP.
	for _, c := range []string{"", "000000", "12345678"} {
		if err := e.svc.Reauth(e.ctx, ntok, c); err == nil {
			t.Fatalf("reauth без верного кода (%q) принят", c)
		}
	}
	if err := e.svc.Reauth(e.ctx, ntok, e.code("owner")); err != nil {
		t.Fatalf("reauth верным кодом после входа по ключу: %v", err)
	}
	if e.count(`SELECT count(*) FROM admin_webauthn_credentials WHERE sign_count = $1 AND last_used_at IS NOT NULL`, int64(a.Counter)) != 1 {
		t.Fatal("счётчик не обновлён")
	}
	// Откат счётчика (клон ключа) — отказ.
	tok3 := e.password("owner")
	ch = e.loginOpts(tok3)
	a.Counter = 3
	if _, err := e.pk.Login(e.ctx, tok3, a.GetRaw(ch, pkRP, pkOrigin, a.Flags, nil)); !errors.Is(err, auth.ErrInvalid) {
		t.Fatalf("откат счётчика: %v", err)
	}
	e.notElevated(tok3, "откат счётчика")
	// Параллельные попытки с одним вызовом: повышается не больше одной.
	tok4 := e.password("owner")
	ch = e.loginOpts(tok4)
	a.Counter = 1000
	body = a.Get(ch, pkRP, pkOrigin)
	var wg sync.WaitGroup
	var mu sync.Mutex
	ok := 0
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := e.pk.Login(e.ctx, tok4, body); err == nil {
				mu.Lock()
				ok++
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	if ok != 1 {
		t.Fatalf("параллельно успешно: %d", ok)
	}
	// TOTP остаётся резервом: та же учётка входит по коду.
	tok5 := e.password("owner")
	if _, err := e.svc.VerifyMFA(e.ctx, tok5, e.code("owner")); err != nil {
		t.Fatalf("TOTP при наличии ключа: %v", err)
	}
	// Без TOTP (сброс через CLI) ключ не заменяет второй фактор: сначала настройка TOTP.
	if _, err := e.owner.Exec(e.ctx, `UPDATE admin_users SET totp_secret = NULL WHERE username = 'owner'`); err != nil {
		t.Fatal(err)
	}
	tok6 := e.password("owner")
	if _, err := e.pk.LoginOptions(e.ctx, tok6); !errors.Is(err, auth.ErrMFAState) {
		t.Fatalf("без TOTP: %v", err)
	}
}

// TestPasskeySyncedCounterZero — синхронизируемые passkey шлют счётчик 0: повторные входы допустимы.
func TestPasskeySyncedCounterZero(t *testing.T) {
	e := newPKEnv(t, 100)
	mtok := e.enroll("owner")
	a := webauthntest.New()
	a.Flags |= webauthntest.BE | webauthntest.BS
	e.register(mtok, "owner", a)
	for i := 0; i < 2; i++ {
		tok := e.password("owner")
		if _, err := e.pk.Login(e.ctx, tok, a.Get(e.loginOpts(tok), pkRP, pkOrigin)); err != nil {
			t.Fatalf("вход %d: %v", i, err)
		}
	}
	// Смена признака «может копироваться» (BE) — отказ.
	tok := e.password("owner")
	if _, err := e.pk.Login(e.ctx, tok, a.GetRaw(e.loginOpts(tok), pkRP, pkOrigin, webauthntest.UP|webauthntest.UV, nil)); !errors.Is(err, auth.ErrInvalid) {
		t.Fatalf("BE изменился: %v", err)
	}
	if ks, _ := e.pk.List(e.ctx, mtok); len(ks) != 1 || !ks[0].Synced {
		t.Fatalf("список: %+v", ks)
	}
}

// TestPasskeyThrottle — неудачи входа по ключу учитываются в общем лимите второго фактора: превышение
// отзывает сессию (снова нужен пароль).
func TestPasskeyThrottle(t *testing.T) {
	e := newPKEnv(t, 3)
	mtok := e.enroll("owner")
	a := webauthntest.New()
	e.register(mtok, "owner", a)
	tok := e.password("owner")
	var err error
	for i := 0; i < 4; i++ {
		ch := e.loginOpts(tok)
		_, err = e.pk.Login(e.ctx, tok, a.Get(ch, pkRP, "https://evil.example.com"))
		if errors.Is(err, auth.ErrThrottled) {
			break
		}
	}
	if !errors.Is(err, auth.ErrThrottled) {
		t.Fatalf("лимит: %v", err)
	}
	if _, err := e.svc.Session(e.ctx, tok); !errors.Is(err, auth.ErrNoSession) {
		t.Fatal("после лимита сессия жива")
	}
}

// TestPasskeyRevokeAsAppRole — список и отзыв только своих ключей, со свежим кодом TOTP; журнал в той же
// транзакции; после отзыва вход по коду работает.
func TestPasskeyRevokeAsAppRole(t *testing.T) {
	e := newPKEnv(t, 100)
	mtok := e.enroll("owner")
	m2 := e.enroll("second")
	a := webauthntest.New()
	id := e.register(mtok, "owner", a)
	if ks, err := e.pk.List(e.ctx, m2); err != nil || len(ks) != 0 {
		t.Fatalf("чужой список: %v %v", ks, err)
	}
	pre := e.password("owner")
	if _, err := e.pk.List(e.ctx, pre); !errors.Is(err, auth.ErrMFAState) {
		t.Fatalf("список без второго фактора: %v", err)
	}
	audit := func() int {
		return e.count(`SELECT count(*) FROM admin_audit_log WHERE action = 'auth.passkey_revoke'`)
	}
	if err := e.pk.Revoke(e.ctx, m2, e.code("second"), id, auth.Actor{}); !errors.Is(err, auth.ErrNotFound) {
		t.Fatalf("чужой ключ: %v", err)
	}
	if err := e.pk.Revoke(e.ctx, mtok, "000000", id, auth.Actor{}); !errors.Is(err, auth.ErrInvalid) {
		t.Fatalf("неверный код: %v", err)
	}
	if err := e.pk.Revoke(e.ctx, mtok, "", id, auth.Actor{}); !errors.Is(err, auth.ErrInvalid) {
		t.Fatalf("без кода: %v", err)
	}
	if audit() != 0 || e.count(`SELECT count(*) FROM admin_webauthn_credentials`) != 1 {
		t.Fatal("ключ удалён или журнал без права")
	}
	if err := e.pk.Revoke(e.ctx, mtok, e.code("owner"), id, auth.Actor{IP: "192.0.2.1"}); err != nil {
		t.Fatal(err)
	}
	if audit() != 1 || e.count(`SELECT count(*) FROM admin_webauthn_credentials`) != 0 {
		t.Fatal("ключ не удалён или нет журнала")
	}
	tok := e.password("owner")
	if _, err := e.pk.LoginOptions(e.ctx, tok); !errors.Is(err, auth.ErrNoPasskey) {
		t.Fatalf("после отзыва: %v", err)
	}
	if _, err := e.svc.VerifyMFA(e.ctx, tok, e.code("owner")); err != nil {
		t.Fatalf("TOTP после отзыва: %v", err)
	}
}

// TestPasskeyConfig — строгая проверка RP ID и Origin.
func TestPasskeyConfig(t *testing.T) {
	ok := []auth.PasskeyConfig{
		{RPID: "example.com", Origins: []string{"https://example.com"}},
		{RPID: "example.com", Origins: []string{"https://admin.example.com:8443"}},
		{RPID: "localhost", Origins: []string{"http://localhost:8081"}, Dev: true},
	}
	bad := []auth.PasskeyConfig{
		{},
		{RPID: "example.com"},
		{RPID: "Example.com", Origins: []string{"https://example.com"}},
		{RPID: "https://example.com", Origins: []string{"https://example.com"}},
		{RPID: "example.com:443", Origins: []string{"https://example.com"}},
		{RPID: "127.0.0.1", Origins: []string{"https://127.0.0.1"}},
		{RPID: "example.com", Origins: []string{"http://example.com"}},
		{RPID: "example.com", Origins: []string{"https://evil.com"}},
		{RPID: "example.com", Origins: []string{"https://notexample.com"}},
		{RPID: "example.com", Origins: []string{"https://example.com/"}},
		{RPID: "example.com", Origins: []string{"https://example.com/admin"}},
		{RPID: "example.com", Origins: []string{"*"}},
		{RPID: "localhost", Origins: []string{"http://localhost:8081"}},
		{RPID: "example.com", Origins: []string{"http://localhost:8081"}, Dev: true},
	}
	for _, c := range ok {
		if err := c.Validate(); err != nil {
			t.Errorf("%+v: %v", c, err)
		}
	}
	for _, c := range bad {
		if err := c.Validate(); err == nil {
			t.Errorf("%+v: принято", c)
		}
	}
}

func (e *pkEnv) handle(user string) []byte {
	e.t.Helper()
	var h []byte
	if err := e.owner.QueryRow(e.ctx, `SELECT webauthn_handle FROM admin_users WHERE username = $1`, user).Scan(&h); err != nil {
		e.t.Fatal(err)
	}
	return h
}

// TestPasskeyDiscoverLoginAsAppRole — вход по ключу вместо пароля (ADR 0062): usernameless
// вызов, сессия без MFA, затем TOTP; отказы не различают учеток; лимит как у пароля.
func TestPasskeyDiscoverLoginAsAppRole(t *testing.T) {
	e := newPKEnv(t, 100)
	mtok := e.enroll("owner")
	a := webauthntest.New()
	a.Handle = e.handle("owner")
	e.register(mtok, "owner", a)
	ip := "198.51.100.10"

	fresh := func() (string, string) {
		e.t.Helper()
		opts, tok, err := e.pk.DiscoverOptions(e.ctx, "", ip)
		if err != nil || tok == "" {
			e.t.Fatalf("options: %v", err)
		}
		var raw map[string]any
		if json.Unmarshal(opts, &raw) != nil {
			e.t.Fatal(opts)
		}
		pk, _ := raw["publicKey"].(map[string]any)
		if pk == nil {
			e.t.Fatal("нет publicKey")
		}
		if ac, ok := pk["allowCredentials"]; ok && ac != nil {
			if s, _ := ac.([]any); len(s) != 0 {
				e.t.Fatalf("allowCredentials не пуст: %v", ac)
			}
		}
		o, _ := webauthntest.ParseOptions(opts)
		if o.PublicKey.Challenge == "" {
			e.t.Fatal("нет challenge")
		}
		return tok, o.PublicKey.Challenge
	}

	tok, ch := fresh()
	if _, err := e.pk.DiscoverLogin(e.ctx, "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", a.Get(ch, pkRP, pkOrigin), ip); !errors.Is(err, auth.ErrInvalid) {
		t.Fatalf("чужая cookie: %v", err)
	}

	stok, err := e.pk.DiscoverLogin(e.ctx, tok, a.Get(ch, pkRP, pkOrigin), ip)
	if err != nil {
		t.Fatal(err)
	}
	se, err := e.svc.Session(e.ctx, stok)
	if err != nil || se.MFA || se.Username != "owner" {
		t.Fatalf("сессия: %+v %v", se, err)
	}
	if _, err := e.pk.DiscoverLogin(e.ctx, tok, a.Get(ch, pkRP, pkOrigin), ip); !errors.Is(err, auth.ErrInvalid) {
		t.Fatalf("повтор вызова: %v", err)
	}
	ntok, err := e.svc.VerifyMFA(e.ctx, stok, e.code("owner"))
	if err != nil {
		t.Fatalf("TOTP после ключа: %v", err)
	}
	se, err = e.svc.Session(e.ctx, ntok)
	if err != nil || !se.MFA {
		t.Fatalf("после TOTP: %+v %v", se, err)
	}
	if _, err := e.svc.Login(e.ctx, "owner", "correct horse battery", ip); err != nil {
		t.Fatalf("пароль: %v", err)
	}

	assertInvalid := func(name string, body func(ch string) []byte) {
		e.t.Helper()
		tok, ch := fresh()
		if _, err := e.pk.DiscoverLogin(e.ctx, tok, body(ch), ip); !errors.Is(err, auth.ErrInvalid) {
			e.t.Fatalf("%s: %v", name, err)
		}
	}
	assertInvalid("чужой Origin", func(ch string) []byte { return a.Get(ch, pkRP, "https://evil.example.com") })
	assertInvalid("чужой RP ID", func(ch string) []byte { return a.Get(ch, "evil.example.com", pkOrigin) })
	assertInvalid("без UV", func(ch string) []byte { return a.GetRaw(ch, pkRP, pkOrigin, webauthntest.UP, nil) })

	tok, ch = fresh()
	*e.clk = e.clk.Add(auth.ChallengeTTL + time.Second)
	if _, err := e.pk.DiscoverLogin(e.ctx, tok, a.Get(ch, pkRP, pkOrigin), ip); !errors.Is(err, auth.ErrInvalid) {
		t.Fatalf("истёкший: %v", err)
	}

	smtok := e.enroll("second")
	b := webauthntest.New()
	b.Handle = e.handle("second")
	e.register(smtok, "second", b)
	if _, err := e.mig.Exec(e.ctx, `UPDATE admin_users SET disabled = true WHERE username = 'second'`); err != nil {
		t.Fatal(err)
	}
	assertInvalid("отключён", func(ch string) []byte { return b.Get(ch, pkRP, pkOrigin) })

	low := newPKEnv(t, 100)
	low.svc.Policy.IPLimit = 3
	low.pk.Auth = low.svc
	for i := 0; i < 3; i++ {
		if _, err := low.pk.DiscoverLogin(low.ctx, "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb", nil, "203.0.113.9"); !errors.Is(err, auth.ErrInvalid) {
			t.Fatalf("попытка %d: %v", i, err)
		}
	}
	if _, err := low.pk.DiscoverLogin(low.ctx, "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb", nil, "203.0.113.9"); !errors.Is(err, auth.ErrThrottled) {
		t.Fatalf("лимит IP: %v", err)
	}
	if _, _, err := low.pk.DiscoverOptions(low.ctx, "", "203.0.113.10"); err != nil {
		t.Fatalf("другой адрес: %v", err)
	}
}
