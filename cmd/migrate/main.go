// Command migrate применяет миграции goose (библиотека, без внешнего CLI) и seed.
//
//	go run ./cmd/migrate up|down|status|reset|seed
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

func main() {
	if len(os.Args) != 2 {
		log.Fatal("usage: migrate up|down|status|reset|seed")
	}
	url := os.Getenv("DATABASE_URL")
	if url == "" {
		log.Fatal("DATABASE_URL не задан")
	}
	db, err := sql.Open("pgx", url)
	if err != nil {
		log.Fatal(err)
	}
	defer db.Close()
	ctx := context.Background()
	if os.Args[1] == "seed" {
		if os.Getenv("APP_ENV") == "production" {
			log.Fatal("seed запрещён в production")
		}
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
	switch os.Args[1] {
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
		err = fmt.Errorf("неизвестная команда %q", os.Args[1])
	}
	if err != nil {
		log.Fatal(err)
	}
	if v, e := p.GetDBVersion(ctx); e == nil {
		fmt.Println("версия схемы:", v)
	}
}
