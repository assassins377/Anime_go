// Command admin управляет учётными записями администраторов (ADR 0005). Работает под ролью-мигратором
// (MIGRATE_DATABASE_URL, на сервере — /opt/anime_go/.env.migrate): рантайм-роль приложения
// создавать и менять учётки не может. Пароль читается из stdin (на терминале — без эха) и нигде не печатается.
//
//	admin create <имя>    — новая учётка, пароль из stdin
//	admin passwd <имя>    — смена пароля (все сессии отзываются)
//	admin disable <имя>   — блокировка (все сессии отзываются); admin enable <имя>
//	admin revoke <имя>    — отзыв всех сессий
//	admin totp-reset <имя> — сброс TOTP и кодов восстановления (при следующем входе — новая настройка), сессии отзываются
//	admin delete <имя>    — удаление учётки и её сессий
//	admin list            — список (имя, заблокирована, создана, активных сессий)
//	admin cleanup         — удаление старых сессий и счётчиков неудачных входов
package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"goanime/internal/auth"
	"goanime/internal/db"
	"goanime/internal/migrate"
)

const usage = "usage: admin create|passwd|disable|enable|revoke|totp-reset|delete <имя> | list | cleanup"

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "admin:", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	if len(args) == 0 {
		return errors.New(usage)
	}
	dsn := os.Getenv("MIGRATE_DATABASE_URL")
	if dsn == "" {
		return errors.New("MIGRATE_DATABASE_URL не задан (роль goanime_migrator; на сервере: set -a; . ./.env.migrate; set +a)")
	}
	user, _, err := migrate.ParseDSN(dsn)
	if err != nil {
		return err
	}
	if user == migrate.AppRole || dsn == os.Getenv("APP_DATABASE_URL") {
		return errors.New("нужна роль-мигратор, а не рантайм-роль приложения")
	}
	cmd, name := args[0], ""
	needName := map[string]bool{"create": true, "passwd": true, "disable": true, "enable": true, "revoke": true, "delete": true, "totp-reset": true}
	if needName[cmd] {
		if len(args) != 2 {
			return errors.New(usage)
		}
		var ok bool
		if name, ok = auth.NormalizeUsername(args[1]); !ok {
			return errors.New("имя: 3–32 символа a-z 0-9 . _ -, начинается с буквы или цифры")
		}
	} else if len(args) != 1 || (cmd != "list" && cmd != "cleanup") {
		return errors.New(usage)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	conn, err := pgx.Connect(ctx, dsn)
	if err != nil {
		return errors.New("не удалось подключиться к БД (MIGRATE_DATABASE_URL)") // DSN не печатаем
	}
	defer conn.Close(context.Background())
	q := db.New(conn)
	one := func(n int64, err error, what string) error {
		if err != nil {
			return err
		}
		if n == 0 {
			return fmt.Errorf("учётная запись %q не найдена", name)
		}
		fmt.Printf("%s: %s\n", name, what)
		return nil
	}
	switch cmd {
	case "create", "passwd":
		pw, err := readPassword()
		if err != nil {
			return err
		}
		h, err := auth.HashPassword(pw)
		if err != nil {
			return err
		}
		if cmd == "create" {
			if _, err := q.CreateAdminUser(ctx, db.CreateAdminUserParams{Username: name, PasswordHash: h}); err != nil {
				return fmt.Errorf("создание: %w", err)
			}
			fmt.Printf("%s: создана\n", name)
			return nil
		}
		tx, err := conn.Begin(ctx)
		if err != nil {
			return err
		}
		defer tx.Rollback(ctx) //nolint:errcheck
		qt := q.WithTx(tx)
		n, err := qt.SetAdminPassword(ctx, db.SetAdminPasswordParams{Username: name, PasswordHash: h})
		if err == nil && n > 0 {
			_, err = qt.RevokeAdminUserSessions(ctx, name)
		}
		if err == nil && n > 0 {
			err = tx.Commit(ctx)
		}
		return one(n, err, "пароль изменён, сессии отозваны")
	case "disable", "enable":
		n, err := q.SetAdminDisabled(ctx, db.SetAdminDisabledParams{Username: name, Disabled: cmd == "disable"})
		if err == nil && n > 0 && cmd == "disable" {
			_, err = q.RevokeAdminUserSessions(ctx, name)
		}
		return one(n, err, map[string]string{"disable": "заблокирована, сессии отозваны", "enable": "разблокирована"}[cmd])
	case "revoke":
		if _, err := q.GetAdminUserByUsername(ctx, name); err != nil {
			return one(0, nil, "")
		}
		n, err := q.RevokeAdminUserSessions(ctx, name)
		if err != nil {
			return err
		}
		fmt.Printf("%s: отозвано сессий: %d\n", name, n)
		return nil
	case "totp-reset":
		tx, err := conn.Begin(ctx)
		if err != nil {
			return err
		}
		defer tx.Rollback(ctx) //nolint:errcheck
		qt := q.WithTx(tx)
		n, err := qt.ResetAdminTOTP(ctx, name)
		if err == nil && n > 0 {
			_, err = qt.DeleteAdminRecoveryCodes(ctx, name)
		}
		if err == nil && n > 0 {
			_, err = qt.RevokeAdminUserSessions(ctx, name)
		}
		if err == nil && n > 0 {
			err = tx.Commit(ctx)
		}
		return one(n, err, "TOTP сброшен, коды восстановления удалены, сессии отозваны")
	case "delete":
		n, err := q.DeleteAdminUser(ctx, name)
		return one(n, err, "удалена")
	case "list":
		us, err := q.ListAdminUsers(ctx)
		if err != nil {
			return err
		}
		for _, u := range us {
			fmt.Printf("%-32s disabled=%-5v totp=%-5v recovery_left=%d created=%s active_sessions=%d\n", u.Username, u.Disabled, u.Totp, u.RecoveryLeft, u.CreatedAt.Time.UTC().Format(time.RFC3339), u.ActiveSessions)
		}
		fmt.Printf("всего: %d\n", len(us))
		return nil
	case "cleanup":
		s, err := q.DeleteStaleAdminSessions(ctx)
		if err != nil {
			return err
		}
		t, err := q.DeleteStaleLoginThrottle(ctx)
		if err != nil {
			return err
		}
		fmt.Printf("удалено сессий: %d, счётчиков: %d\n", s, t)
		return nil
	}
	return errors.New(usage)
}

// readPassword: на терминале — запрос дважды без эха (stty), иначе — первая строка stdin.
func readPassword() (string, error) {
	fi, err := os.Stdin.Stat()
	if err != nil {
		return "", err
	}
	r := bufio.NewReader(os.Stdin)
	if fi.Mode()&os.ModeCharDevice == 0 {
		return readLine(r)
	}
	stty := func(arg string) {
		c := exec.Command("stty", arg)
		c.Stdin = os.Stdin
		_ = c.Run()
	}
	stty("-echo")
	defer stty("echo")
	fmt.Fprint(os.Stderr, "Пароль: ")
	p1, err := readLine(r)
	fmt.Fprintln(os.Stderr)
	if err != nil {
		return "", err
	}
	fmt.Fprint(os.Stderr, "Ещё раз: ")
	p2, err := readLine(r)
	fmt.Fprintln(os.Stderr)
	if err != nil {
		return "", err
	}
	if p1 != p2 {
		return "", errors.New("пароли не совпадают")
	}
	return p1, nil
}

func readLine(r *bufio.Reader) (string, error) {
	s, err := r.ReadString('\n')
	if err != nil && s == "" {
		return "", errors.New("пароль не передан в stdin")
	}
	return strings.TrimRight(s, "\r\n"), nil
}
