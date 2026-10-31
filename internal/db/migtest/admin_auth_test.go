package migtest

import (
	"context"
	"errors"
	"strings"
	"testing"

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
	svc := auth.Service{Q: db.New(app), Policy: auth.Policy{UserLimit: 3, IPLimit: 5}}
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
