package migrate

import (
	"strings"
	"testing"
)

func TestGuard(t *testing.T) {
	full := func(cmd, env string) GuardInput {
		return GuardInput{Cmd: cmd, AppEnv: env, Force: true, ConfirmEnv: env, ConfirmDB: "goanime", DBName: "goanime", DBUser: "goanime_migrator"}
	}
	with := func(in GuardInput, f func(*GuardInput)) GuardInput { f(&in); return in }
	cases := []struct {
		name string
		in   GuardInput
		want string // "" — разрешено, иначе подстрока ошибки
	}{
		{"up в prod", GuardInput{Cmd: "up", AppEnv: "prod"}, ""},
		{"status без env", GuardInput{Cmd: "status"}, ""},
		{"неизвестная команда", GuardInput{Cmd: "drop", AppEnv: "dev"}, "неизвестная"},
		{"dev reset", GuardInput{Cmd: "reset", AppEnv: "dev", DBName: "goanime", DBUser: "goanime_migrator"}, ""},
		{"dev seed", GuardInput{Cmd: "seed", AppEnv: "dev"}, ""},
		{"dev down", GuardInput{Cmd: "down", AppEnv: "dev"}, ""},
		{"test только --force", GuardInput{Cmd: "reset", AppEnv: "test", Force: true, DBName: "goanime"}, "--confirm-env=test"},
		{"test подтверждения без --force", with(full("seed", "test"), func(g *GuardInput) { g.Force = false }), "--force"},
		{"test полное подтверждение seed", full("seed", "test"), ""},
		{"test полное подтверждение reset", full("reset", "test"), ""},
		{"test полное подтверждение down", full("down", "test"), ""},
		{"неверное имя БД", with(full("down", "test"), func(g *GuardInput) { g.ConfirmDB = "other" }), "--confirm-db=goanime"},
		{"неверное окружение", with(full("down", "test"), func(g *GuardInput) { g.ConfirmEnv = "dev" }), "--confirm-env=test"},
		{"нет имени БД в URL", with(full("down", "test"), func(g *GuardInput) { g.DBName, g.ConfirmDB = "", "" }), "имя БД"},
		{"APP_ENV не задан", full("reset", ""), "APP_ENV не задан"},
		{"prod reset", full("reset", "prod"), "prod"},
		{"prod seed", full("seed", "prod"), "prod"},
		{"prod down полное подтверждение", full("down", "prod"), ""},
		{"production reset", full("reset", "production"), "prod"},
		{"production seed", full("seed", "production"), "prod"},
		{"production down полное подтверждение", full("down", "production"), ""},
		{"prod down только --force", GuardInput{Cmd: "down", AppEnv: "prod", Force: true, DBName: "goanime"}, "--confirm-env=prod"},
		{"prod down неверная БД", with(full("down", "prod"), func(g *GuardInput) { g.ConfirmDB = "goanime_test" }), "--confirm-db"},
		{"роль приложения даже в dev", with(full("reset", "dev"), func(g *GuardInput) { g.DBUser = AppRole }), "рантайм-роль"},
		{"DSN как у приложения", with(full("down", "test"), func(g *GuardInput) { g.SameAsApp = true }), "рантайм-роль"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			err := Guard(c.in)
			switch {
			case c.want == "" && err != nil:
				t.Fatalf("ожидалось разрешение, получено %v", err)
			case c.want != "" && err == nil:
				t.Fatalf("ожидался отказ с %q", c.want)
			case c.want != "" && !strings.Contains(err.Error(), c.want):
				t.Fatalf("ошибка %q не содержит %q", err, c.want)
			}
		})
	}
}

func TestParseDSN(t *testing.T) {
	for _, dsn := range []string{
		"postgres://goanime_migrator:s3cret@127.0.0.1:5433/goanime?sslmode=disable",
		"host=127.0.0.1 port=5433 dbname=goanime sslmode=disable user=goanime_migrator password=s3cret",
	} {
		u, d, err := ParseDSN(dsn)
		if err != nil || u != "goanime_migrator" || d != "goanime" {
			t.Fatalf("%q %q %v", u, d, err)
		}
	}
	_, _, err := ParseDSN("postgres://u:s3cret@host:notaport/db")
	if err == nil {
		t.Fatal("ожидалась ошибка")
	}
	if strings.Contains(err.Error(), "s3cret") {
		t.Fatal("пароль попал в ошибку")
	}
}
