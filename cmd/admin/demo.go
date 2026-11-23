package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"goanime/internal/db"
	"goanime/internal/democatalog"
	"goanime/internal/manage"
	"goanime/internal/poster"
)

// demo-seed / demo-purge — демонстрационные карточки каталога (ADR 0072).
// Серии и записи прав не создаются. Удаление: admin demo-purge --yes
// (без --yes или с --dry-run — только список).
func demoCatalog(dsn string, args []string) error {
	if len(args) == 0 || (args[0] != "demo-seed" && args[0] != "demo-purge") {
		return errors.New("usage: admin demo-seed | demo-purge [--dry-run|--yes]")
	}
	cmd := args[0]
	dry, yes := false, false
	for _, a := range args[1:] {
		switch a {
		case "--dry-run":
			dry = true
		case "--yes":
			yes = true
		default:
			return fmt.Errorf("usage: admin %s [--dry-run|--yes]", cmd)
		}
	}
	if cmd == "demo-seed" && (dry || yes) {
		return errors.New("usage: admin demo-seed")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	conn, err := pgx.Connect(ctx, dsn)
	if err != nil {
		return errors.New("не удалось подключиться к БД (MIGRATE_DATABASE_URL)")
	}
	defer conn.Close(context.Background())
	s := manage.Service{DB: conn}
	k, err := db.New(conn).GetKillSwitch(ctx, "publication")
	if err != nil {
		s.PublishOff = true
	} else {
		s.PublishOff = !k.Enabled
	}
	if dir := strings.TrimSpace(os.Getenv("APP_POSTER_UPLOAD_DIR")); dir != "" {
		st, err := poster.Open(dir)
		if err != nil {
			return err
		}
		s.Posters = st
	}
	actor := manage.Actor{Name: cliActor()}
	switch cmd {
	case "demo-seed":
		created, updated, items, err := democatalog.Seed(ctx, s, actor)
		if err != nil {
			return err
		}
		for _, it := range items {
			fmt.Println(it.Line())
		}
		fmt.Printf("demo-seed: создано %d, обновлено %d\n", created, updated)
		return nil
	default:
		list, err := democatalog.List(ctx, db.New(conn))
		if err != nil {
			return err
		}
		for _, it := range list {
			fmt.Println(it.Line())
		}
		if !yes || dry {
			fmt.Printf("demo-purge: %d записей (удаление только с --yes)\n", len(list))
			return nil
		}
		n, _, err := democatalog.Purge(ctx, s, actor)
		if err != nil {
			return err
		}
		fmt.Printf("demo-purge: удалено %d\n", n)
		return nil
	}
}
