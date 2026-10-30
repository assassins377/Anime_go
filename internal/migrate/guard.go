package migrate

import (
	"errors"
	"fmt"
	"net/url"
	"strings"
)

// Destructive — команды, меняющие или стирающие данные.
var Destructive = map[string]bool{"down": true, "reset": true, "seed": true}

// AppRole — рантайм-роль веб-приложения (ADR 0003); разрушающие команды под ней запрещены.
const AppRole = "goanime_app"

// GuardInput — всё, что нужно для решения о запуске команды.
type GuardInput struct {
	Cmd        string
	AppEnv     string // APP_ENV
	Force      bool   // --force
	ConfirmEnv string // --confirm-env или MIGRATE_CONFIRM_ENV
	ConfirmDB  string // --confirm-db или MIGRATE_CONFIRM_DB
	DBName     string // имя БД из MIGRATE_DATABASE_URL
	DBUser     string // пользователь из MIGRATE_DATABASE_URL
	SameAsApp  bool   // MIGRATE_DATABASE_URL совпадает с APP_DATABASE_URL
}

// Guard решает, можно ли выполнить команду; nil — можно.
//
//   - up/status — всегда;
//   - разрушающие никогда не выполняются под рантайм-ролью приложения;
//   - dev — разрушающие без подтверждений;
//   - вне dev — нужны --force И --confirm-env=<APP_ENV> И --confirm-db=<имя БД>;
//   - prod/production — reset и seed запрещены всегда, down (ровно одна версия) — с полным подтверждением.
func Guard(in GuardInput) error {
	switch in.Cmd {
	case "up", "status":
		return nil
	case "down", "reset", "seed":
	default:
		return fmt.Errorf("неизвестная команда %q", in.Cmd)
	}
	if in.DBUser == AppRole || in.SameAsApp {
		return fmt.Errorf("%s запрещён: MIGRATE_DATABASE_URL указывает на рантайм-роль приложения; нужна роль-мигратор", in.Cmd)
	}
	if in.AppEnv == "dev" {
		return nil
	}
	if in.AppEnv == "" {
		return fmt.Errorf("%s запрещён: APP_ENV не задан", in.Cmd)
	}
	if IsProd(in.AppEnv) && in.Cmd != "down" {
		return fmt.Errorf("%s запрещён в APP_ENV=prod без исключений", in.Cmd)
	}
	if in.DBName == "" {
		return fmt.Errorf("%s запрещён: не удалось определить имя БД из MIGRATE_DATABASE_URL", in.Cmd)
	}
	var miss []string
	if !in.Force {
		miss = append(miss, "--force")
	}
	if in.ConfirmEnv != in.AppEnv {
		miss = append(miss, fmt.Sprintf("--confirm-env=%s (получено %q)", in.AppEnv, in.ConfirmEnv))
	}
	if in.ConfirmDB != in.DBName {
		miss = append(miss, fmt.Sprintf("--confirm-db=%s (получено %q)", in.DBName, in.ConfirmDB))
	}
	if len(miss) > 0 {
		return fmt.Errorf("%s запрещён вне dev (APP_ENV=%s): нужно %s", in.Cmd, in.AppEnv, strings.Join(miss, ", "))
	}
	return nil
}

// ParseDSN возвращает пользователя и имя БД из postgres://user:pass@host/db; пароль не возвращается и не попадает в ошибки.
func ParseDSN(dsn string) (user, dbname string, err error) {
	u, err := url.Parse(dsn)
	if err != nil || (u.Scheme != "postgres" && u.Scheme != "postgresql") {
		return "", "", errors.New("MIGRATE_DATABASE_URL: ожидается postgres://user@host/db")
	}
	return u.User.Username(), strings.TrimPrefix(u.Path, "/"), nil
}

// IsProd — боевое окружение: APP_ENV=prod или production (на сервере сейчас production).
func IsProd(env string) bool { return env == "prod" || env == "production" }
