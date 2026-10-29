// Command migrate применяет миграции goose (библиотека, без внешнего CLI) и seed.
//
//	go run ./cmd/migrate [--force] up|down|status|reset|seed
//
// Разрушающие команды (down, reset, seed) выполняются только при APP_ENV=dev или с --force.
package main

import (
	"context"
	"database/sql"
	"fmt"
	"log"
	"os"

	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"

	dbfiles "goanime/db"
	"goanime/internal/migrate"
)

// destructive — команды, меняющие или стирающие данные.
var destructive = map[string]bool{"down": true, "reset": true, "seed": true}

func main() {
	args := os.Args[1:]
	force := false
	if len(args) > 0 && args[0] == "--force" {
		force, args = true, args[1:]
	}
	if len(args) != 1 {
		log.Fatal("usage: migrate [--force] up|down|status|reset|seed")
	}
	cmd := args[0]
	if destructive[cmd] && os.Getenv("APP_ENV") != "dev" && !force {
		log.Fatalf("%s запрещён: нужен APP_ENV=dev (сейчас %q) или флаг --force", cmd, os.Getenv("APP_ENV"))
	}
	// Только роль-владелец (goanime_migrator); веб-приложение этот DSN не получает (ADR 0003).
	url := os.Getenv("MIGRATE_DATABASE_URL")
	if url == "" {
		log.Fatal("MIGRATE_DATABASE_URL не задан")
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
