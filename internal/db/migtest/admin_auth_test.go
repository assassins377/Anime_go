package migtest

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base32"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"goanime/internal/auth"
	"goanime/internal/db"
)

// TestAdminAuthAsAppRole: учётку создаёт мигратор (как bin/admin), весь вход/выход работает под goanime_app,
// а менять учётки, удалять сессии и править чужие колонки рантайм-роль не может (ADR 0005).
func TestAdminAuthAsAppRole(t *testing.T) {
	ctx := context.Background()
	url := migratedAsOwner(t)
	mig, err := pgxpool.New(ctx, asRole(t, url, migratorRole))
	if err != nil {
		t.Fatal(err)
	}
	defer mig.Close()
	h, err := auth.HashPassword("correct horse battery")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.New(mig).CreateAdminUser(ctx, db.CreateAdminUserParams{Username: "owner", PasswordHash: h}); err != nil {
		t.Fatalf("создание учётки мигратором: %v", err)
	}
	if _, err := db.New(mig).CreateAdminUser(ctx, db.CreateAdminUserParams{Username: "Bad Name", PasswordHash: h}); err == nil {
		t.Fatal("CHECK на имя не сработал")
	}
	if _, err := db.New(mig).CreateAdminUser(ctx, db.CreateAdminUserParams{Username: "plain", PasswordHash: "secret"}); err == nil {
		t.Fatal("CHECK на формат хеша не сработал")
	}

	app, err := pgxpool.New(ctx, asRole(t, url, appRole))
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	key := make([]byte, 32)
	_, _ = rand.Read(key)
	box, _ := auth.NewBox(key)
	svc := auth.Service{Q: db.New(app), Box: box, Policy: auth.Policy{UserLimit: 3, IPLimit: 5}}
	if _, err := svc.Login(ctx, "owner", "wrong password!", "192.0.2.1"); !errors.Is(err, auth.ErrInvalid) {
		t.Fatalf("неверный пароль: %v", err)
	}
	if _, err := svc.Login(ctx, "nobody", "wrong password!", "192.0.2.1"); !errors.Is(err, auth.ErrInvalid) {
		t.Fatalf("неизвестное имя: %v", err)
	}
	tok, err := svc.Login(ctx, "owner", "correct horse battery", "192.0.2.1")
	if err != nil {
		t.Fatalf("вход под %s: %v", appRole, err)
	}
	if s, err := svc.Session(ctx, tok); err != nil || s.Username != "owner" {
		t.Fatalf("сессия: %+v %v", s, err)
	}
	var stored int
	if err := mig.QueryRow(ctx, `SELECT count(*) FROM admin_sessions WHERE token_hash = $1`, auth.HashToken(tok)).Scan(&stored); err != nil || stored != 1 {
		t.Fatalf("в БД должен лежать sha256 токена: %d %v", stored, err)
	}
	if s, _ := svc.Session(ctx, tok); s.MFA || s.HasTOTP {
		t.Fatalf("после пароля без TOTP: %+v", s)
	}
	// Настройка TOTP под goanime_app: секрет зашифрован, коды восстановления — хеши, сессия повышается с ротацией.
	en, err := svc.BeginEnroll(ctx, tok)
	if err != nil {
		t.Fatalf("настройка: %v", err)
	}
	sec, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(strings.ReplaceAll(en.Secret, " ", ""))
	if err != nil {
		t.Fatal(err)
	}
	code := auth.TOTPCode(sec, auth.TOTPStep(time.Now()))
	mtok, codes, err := svc.CompleteEnroll(ctx, tok, code)
	if err != nil || len(codes) != 10 {
		t.Fatalf("включение TOTP: %v", err)
	}
	if s, err := svc.Session(ctx, mtok); err != nil || !s.MFA {
		t.Fatalf("повышенная сессия: %+v %v", s, err)
	}
	var sealed []byte
	var nCodes int
	if err := mig.QueryRow(ctx, `SELECT totp_secret, (SELECT count(*) FROM admin_recovery_codes) FROM admin_users WHERE username = 'owner'`).Scan(&sealed, &nCodes); err != nil || nCodes != 10 || bytes.Contains(sealed, sec) {
		t.Fatalf("секрет/коды в БД: %d %v", nCodes, err)
	}
	// Повтор того же кода при новом входе отклоняется (totp_last_step), код восстановления — один раз.
	tokB, _ := svc.Login(ctx, "owner", "correct horse battery", "192.0.2.1")
	if _, err := svc.VerifyMFA(ctx, tokB, code); !errors.Is(err, auth.ErrInvalid) {
		t.Fatalf("повтор кода: %v", err)
	}
	if _, err := svc.VerifyMFA(ctx, tokB, codes[0]); err != nil {
		t.Fatalf("код восстановления: %v", err)
	}
	tokC, _ := svc.Login(ctx, "owner", "correct horse battery", "192.0.2.1")
	if _, err := svc.VerifyMFA(ctx, tokC, codes[0]); !errors.Is(err, auth.ErrInvalid) {
		t.Fatalf("повторный код восстановления: %v", err)
	}
	// Сброс TOTP (как bin/admin totp-reset) — снова обязательная настройка.
	mq := db.New(mig)
	if n, err := mq.ResetAdminTOTP(ctx, "owner"); err != nil || n != 1 {
		t.Fatal(n, err)
	}
	if _, err := mq.DeleteAdminRecoveryCodes(ctx, "owner"); err != nil {
		t.Fatal(err)
	}
	if s, _ := svc.Session(ctx, tokC); s.HasTOTP {
		t.Fatal("после сброса TOTP всё ещё включён")
	}
	if _, err := mig.Exec(ctx, `UPDATE login_throttle SET failures = 0`); err != nil {
		t.Fatal(err)
	}
	if err := svc.Logout(ctx, tok); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Session(ctx, tok); !errors.Is(err, auth.ErrNoSession) {
		t.Fatalf("после выхода: %v", err)
	}
	// Запирание имени по счётчику в PostgreSQL.
	for i := 0; i < 3; i++ {
		_, _ = svc.Login(ctx, "owner", "wrong password!", "198.51.100.1")
	}
	if _, err := svc.Login(ctx, "owner", "correct horse battery", "203.0.113.9"); !errors.Is(err, auth.ErrInvalid) {
		t.Fatalf("запертое имя: %v", err)
	}
	// Лимит по адресу → ErrThrottled.
	for i := 0; i < 5; i++ {
		_, _ = svc.Login(ctx, "x"+strings.Repeat("y", i+2), "wrong password!", "198.51.100.200")
	}
	if _, err := svc.Login(ctx, "someone", "wrong password!", "198.51.100.200"); !errors.Is(err, auth.ErrThrottled) {
		t.Fatalf("лимит адреса: %v", err)
	}
	// Отключённая учётка: сессия перестаёт действовать сразу.
	if _, err := mig.Exec(ctx, `UPDATE login_throttle SET failures = 0`); err != nil {
		t.Fatal(err)
	}
	tok2, err := svc.Login(ctx, "owner", "correct horse battery", "203.0.113.10")
	if err != nil {
		t.Fatal(err)
	}
	if n, err := db.New(mig).SetAdminDisabled(ctx, db.SetAdminDisabledParams{Username: "owner", Disabled: true}); err != nil || n != 1 {
		t.Fatal(n, err)
	}
	if _, err := svc.Session(ctx, tok2); !errors.Is(err, auth.ErrNoSession) {
		t.Fatalf("сессия заблокированной учётки: %v", err)
	}

	for _, sql := range []string{
		`INSERT INTO admin_users (username, password_hash) VALUES ('evil', '$argon2id$x')`,
		`UPDATE admin_users SET disabled = false`,
		`UPDATE admin_users SET password_hash = password_hash`,
		`DELETE FROM admin_users`,
		`DELETE FROM admin_sessions`,
		`UPDATE admin_sessions SET user_id = user_id`,
		`UPDATE admin_sessions SET expires_at = expires_at`,
		`UPDATE admin_sessions SET token_hash = token_hash`,
		`DELETE FROM login_throttle`,
		`UPDATE login_throttle SET key = key`,
		`TRUNCATE admin_sessions`,
		`TRUNCATE login_throttle`,
		`SELECT nextval('admin_users_id_seq')`,
		`ALTER TABLE admin_users ADD COLUMN evil int`,
		`UPDATE admin_users SET username = username`,
		`DELETE FROM admin_recovery_codes`,
		`UPDATE admin_recovery_codes SET code_hash = code_hash`,
		`UPDATE admin_recovery_codes SET user_id = user_id`,
		`TRUNCATE admin_recovery_codes`,
	} {
		tx, err := app.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		_, err = tx.Exec(ctx, sql)
		_ = tx.Rollback(ctx)
		if err == nil {
			t.Errorf("под %s выполнилось запрещённое: %s", appRole, sql)
		} else if !strings.Contains(err.Error(), "42501") && !strings.Contains(err.Error(), "must be owner") {
			t.Errorf("%s: ожидалась ошибка прав, получено %v", sql, err)
		}
	}
}
