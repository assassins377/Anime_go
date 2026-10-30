// Command migrate применяет миграции goose (библиотека, без внешнего CLI) и seed.
//
//	go run ./cmd/migrate [--force] [--confirm-env=ENV] [--confirm-db=DB] up|down|status|reset|seed
//
// Разрушающие команды (down, reset, seed): в APP_ENV=dev — свободно; вне dev — только с --force
// И --confirm-env=<APP_ENV> И --confirm-db=<имя БД из MIGRATE_DATABASE_URL> (или MIGRATE_CONFIRM_ENV /
// MIGRATE_CONFIRM_DB для CI); в APP_ENV=prod|production reset и seed запрещены, down откатывает одну версию.
// Подключение — только MIGRATE_DATABASE_URL (роль-мигратор), никогда рантайм-роль приложения (ADR 0003).
package main

import (
	"context"
	"database/sql"
	"flag"
	"fmt"
	"log"
	"os"
	"os/user"

	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"

	dbfiles "goanime/db"
	"goanime/internal/migrate"
)

const usage = "usage: migrate [--force] [--confirm-env=ENV] [--confirm-db=DB] up|down|status|reset|seed"

func main() {
	fs := flag.NewFlagSet("migrate", flag.ExitOnError)
	fs.Usage = func() { fmt.Fprintln(os.Stderr, usage) }
	force := fs.Bool("force", false, "разрешить разрушающую команду вне dev (вместе с подтверждениями)")
	confirmEnv := fs.String("confirm-env", os.Getenv("MIGRATE_CONFIRM_ENV"), "должно совпасть с APP_ENV")
	confirmDB := fs.String("confirm-db", os.Getenv("MIGRATE_CONFIRM_DB"), "должно совпасть с именем БД в MIGRATE_DATABASE_URL")
	_ = fs.Parse(os.Args[1:])
	if fs.NArg() != 1 {
		log.Fatal(usage)
	}
	cmd := fs.Arg(0)
	// Только роль-владелец (goanime_migrator); веб-приложение этот DSN не получает (ADR 0003).
	url := os.Getenv("MIGRATE_DATABASE_URL")
	if url == "" {
		log.Fatal("MIGRATE_DATABASE_URL не задан")
	}
	in := migrate.GuardInput{Cmd: cmd, AppEnv: os.Getenv("APP_ENV"), Force: *force, ConfirmEnv: *confirmEnv, ConfirmDB: *confirmDB}
	if migrate.Destructive[cmd] {
		var err error
		if in.DBUser, in.DBName, err = migrate.ParseDSN(url); err != nil {
			log.Fatal(err)
		}
		app := os.Getenv("APP_DATABASE_URL")
		in.SameAsApp = app != "" && app == url
	}
	if err := migrate.Guard(in); err != nil {
		log.Fatal(err)
	}
	if migrate.Destructive[cmd] {
		osUser := "?"
		if u, err := user.Current(); err == nil {
			osUser = u.Username
		}
		// log пишет в stderr; пароль из URL не выводится.
		log.Printf("РАЗРУШАЮЩАЯ КОМАНДА: cmd=%s env=%q db=%s db_user=%s os_user=%s force=%t", cmd, in.AppEnv, in.DBName, in.DBUser, osUser, *force)
	}
	db, err := sql.Open("pgx", url)
	if err != nil {
		log.Fatal(err)
	}
	defer db.Close()
	ctx := context.Background()
	if cmd == "seed" {
		if _, err := db.ExecContext(ctx, dbfiles.Seed); err != nil {
			log.Fatal(err)
		}
		fmt.Println("seed загружен")
		return
	}
	p, err := migrate.NewProvider(db)
	if err != nil {
		log.Fatal(err)
	}
	switch cmd {
	case "up":
		_, err = p.Up(ctx)
	case "down":
		_, err = p.Down(ctx)
	case "reset":
		_, err = p.DownTo(ctx, 0)
	case "status":
		var st []*goose.MigrationStatus
		if st, err = p.Status(ctx); err == nil {
			for _, s := range st {
				fmt.Printf("%-8s %s\n", s.State, s.Source.Path)
			}
		}
	default:
		err = fmt.Errorf("неизвестная команда %q", cmd)
	}
	if err != nil {
		log.Fatal(err)
	}
	if v, e := p.GetDBVersion(ctx); e == nil {
		fmt.Println("версия схемы:", v)
	}
}
