package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"goanime/internal/db"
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
	case args[0] == "viewer-delete" && len(args) == 2:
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
	if args[0] == "viewer-delete" {
		return viewerDelete(ctx, conn, args[1])
	}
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

// viewerDelete — удаление аккаунта зрителя по запросу (ADR 0087): общая функция БД delete_viewer_accounts
// (каскад как при самостоятельном и неактивном удалении; комментарии остаются без привязки). Запись
// журнала — в той же транзакции, без адреса. Санкции не мешают: решение принимает персонал.
func viewerDelete(ctx context.Context, conn *pgx.Conn, email string) error {
	e, ok := viewer.NormalizeEmail(email)
	if !ok {
		return errors.New("неверный адрес электронной почты")
	}
	t, err := conn.Begin(ctx)
	if err != nil {
		return err
	}
	defer t.Rollback(ctx) //nolint:errcheck
	q := db.New(t)
	u, err := q.GetViewerByEmail(ctx, e)
	if errors.Is(err, pgx.ErrNoRows) {
		return errors.New("зритель с таким адресом не найден")
	}
	if err != nil {
		return err
	}
	n, err := q.DeleteViewerAccounts(ctx, []int64{u.ID})
	if err != nil {
		return err
	}
	if n != 1 {
		return errors.New("аккаунт не удалён")
	}
	if err := q.InsertAdminAudit(ctx, db.InsertAdminAuditParams{Actor: cliActor(), Action: "viewer.delete", ObjectType: "viewer",
		ObjectID: pgtype.Int8{Int64: u.ID, Valid: true}, Details: []byte(`{"by":"request"}`)}); err != nil {
		return fmt.Errorf("журнал: %w", err)
	}
	if err := t.Commit(ctx); err != nil {
		return err
	}
	fmt.Printf("аккаунт #%d удалён: личные данные удалены, комментарии остались как «Удалённый аккаунт»; файл аватара удалит avatars-gc\n", u.ID)
	return nil
}
