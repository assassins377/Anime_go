package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"goanime/internal/viewer"
)

// viewers — команды invite и viewers (ADR 0014). Ссылка приглашения печатается только в stdout.
func viewers(dsn string, args []string) error {
	base := strings.TrimRight(os.Getenv("APP_BASE_URL"), "/")
	switch {
	case args[0] == "invite" && len(args) == 2:
		if !strings.HasPrefix(base, "http://") && !strings.HasPrefix(base, "https://") {
			return errors.New("APP_BASE_URL не задан: нужен внешний адрес сайта для ссылки")
		}
	case args[0] == "viewers" && len(args) == 1:
	default:
		return errors.New(usage)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	conn, err := pgx.Connect(ctx, dsn)
	if err != nil {
		return errors.New("не удалось подключиться к БД (MIGRATE_DATABASE_URL)")
	}
	defer conn.Close(context.Background())
	s := viewer.Service{DB: conn, BaseURL: base}
	if args[0] == "viewers" {
		vs, err := s.Viewers(ctx)
		if err != nil {
			return err
		}
		for _, v := range vs {
			fmt.Printf("%-40s disabled=%-5v created=%s active_sessions=%d\n", v.Email, v.Disabled, v.CreatedAt.Time.UTC().Format(time.RFC3339), v.ActiveSessions)
		}
		fmt.Printf("всего: %d\n", len(vs))
		return nil
	}
	inv, err := s.CreateInvite(ctx, viewer.Actor{Name: cliActor()}, args[1])
	switch {
	case errors.Is(err, viewer.ErrEmail):
		return errors.New("неверный адрес электронной почты")
	case errors.Is(err, viewer.ErrExists):
		return errors.New("с этим адресом аккаунт уже есть")
	case err != nil:
		return err
	}
	fmt.Printf("приглашение #%d создано, действует 7 дней. Одноразовая ссылка (передайте только адресату):\n%s\n", inv.ID, inv.Link)
	return nil
}
