package main

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"goanime/internal/db"
)

// publication — bin/admin publication on|off|status: выключатель публикации в БД (L3 O3, ADR 0028).
// Действует сразу, без перезапуска, на приложение и на ручной SQL (триггер publication_guard).
// Журнал пишет триггер kill_switches_audit; автор — cli:<пользователь> (goanime.actor этой транзакции).
// APP_PUBLICATION в .env приложения остаётся: публикация возможна, только если включены оба.
func publication(dsn string, args []string) error {
	if len(args) != 2 || (args[1] != "on" && args[1] != "off" && args[1] != "status") {
		return errors.New("usage: admin publication on|off|status")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	conn, err := pgx.Connect(ctx, dsn)
	if err != nil {
		return errors.New("не удалось подключиться к БД (MIGRATE_DATABASE_URL)")
	}
	defer conn.Close(context.Background())
	q := db.New(conn)
	show := func() error {
		k, err := q.GetKillSwitch(ctx, "publication")
		if errors.Is(err, pgx.ErrNoRows) {
			fmt.Println("publication: строки нет — публикация запрещена (fail-closed)")
			return nil
		}
		if err != nil {
			return err
		}
		fmt.Printf("publication: %s (изменено %s UTC, %s)\n", map[bool]string{true: "on", false: "off"}[k.Enabled],
			k.ChangedAt.Time.UTC().Format("2006-01-02 15:04:05"), k.ChangedBy)
		return nil
	}
	if args[1] == "status" {
		return show()
	}
	t, err := conn.Begin(ctx)
	if err != nil {
		return err
	}
	defer t.Rollback(ctx) //nolint:errcheck
	qt := q.WithTx(t)
	if err := qt.SetAuditActor(ctx, cliActor()); err != nil {
		return err
	}
	n, err := qt.SetKillSwitch(ctx, db.SetKillSwitchParams{Name: "publication", Enabled: args[1] == "on"})
	if err != nil {
		return err
	}
	if err := t.Commit(ctx); err != nil {
		return err
	}
	if n == 0 {
		fmt.Println("без изменений")
	}
	return show()
}
