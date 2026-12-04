package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"time"

	"github.com/jackc/pgx/v5"

	"goanime/internal/db"
	"goanime/internal/poster"
	"goanime/internal/retention"
)

// retentionPurge — retention-purge [--dry-run] (ADR 0085, неактивные аккаунты — ADR 0086): окончательное удаление по срокам
// RETENTION_*. Каждый реальный запуск оставляет запись retention.purge со счётчиками (даже нулевыми)
// — по ней метрики приложения видят, что очистка жива. --dry-run только считает и ничего не пишет.
func retentionPurge(dsn string, args []string) error {
	dry := false
	switch {
	case len(args) == 0:
	case len(args) == 1 && args[0] == "--dry-run":
		dry = true
	default:
		return errors.New(usage)
	}
	p, err := retention.FromEnv(os.Getenv)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
	defer cancel()
	conn, err := pgx.Connect(ctx, dsn)
	if err != nil {
		return errors.New("не удалось подключиться к БД (MIGRATE_DATABASE_URL)")
	}
	defer conn.Close(context.Background())
	// Пакетам — короткий lock_timeout: строку держит рантайм → пакет упадёт, остаток — следующей ночью.
	if _, err := conn.Exec(ctx, "SET lock_timeout = '5s'"); err != nil {
		return err
	}
	res, runErr := retention.Run(ctx, conn, p, dry)
	failed, ferr := retention.FailedWarnings(ctx, conn)
	runErr = errors.Join(runErr, ferr)
	if dry {
		fmt.Printf("сроки хранения (проверка, ничего не удалено): к удалению %s\n", res)
		fmt.Printf("неактивные аккаунты: писем-предупреждений с ошибкой отправки (учётки не удаляются): %d\n", failed)
		return runErr
	}
	// Журнал — и при частичной ошибке: удалённое уже удалено.
	det := retention.Details(res, p)
	det["inactive_warnings_failed"] = failed
	if runErr != nil {
		det["error"] = true
	}
	t, err := conn.Begin(ctx)
	if err != nil {
		return errors.Join(runErr, err)
	}
	defer t.Rollback(ctx) //nolint:errcheck
	if err := audit(ctx, db.New(t), "retention.purge", 0, det); err != nil {
		return errors.Join(runErr, fmt.Errorf("журнал: %w", err))
	}
	if err := t.Commit(ctx); err != nil {
		return errors.Join(runErr, err)
	}
	fmt.Printf("сроки хранения: удалено %s (всего %d)\n", res, res.Total())
	fmt.Printf("неактивные аккаунты: писем-предупреждений с ошибкой отправки (учётки не удаляются): %d\n", failed)
	return runErr
}

type txFunc = func(action string, f func(q *db.Queries) (n int64, id int64, det map[string]any, err error)) (int64, error)

// avatarsOrphanGC — одобренные (корневые) файлы аватаров без ссылки ни из одной учётки (ADR 0085):
// остаются после ручного удаления учётки или прерванной замены. Порядок как у постеров: сначала
// листинг, затем ключи из БД, перед unlink — повторная проверка строки. Возраст — от последнего
// изменения inode (ctime): одобрение переносит старый файл rename'ом, до транзакции в БД.
func avatarsOrphanGC(ctx context.Context, q *db.Queries, st *poster.Store, tx txFunc, dry bool) error {
	now, err := avatarGCNow()
	if err != nil {
		return err
	}
	cands, err := st.StaleChanged(orphanGrace, now)
	if err != nil {
		return err
	}
	keys, err := q.ListAvatarFileKeys(ctx)
	if err != nil {
		return err
	}
	used := make(map[string]bool, len(keys))
	for _, k := range keys {
		used[k] = true
	}
	var removed []string
	for _, c := range cands {
		if c.Key != "" && used[c.Key] {
			continue
		}
		if dry {
			removed = append(removed, c.Name)
			continue
		}
		if c.Key != "" {
			ok, err := q.AvatarFileKeyInUse(ctx, c.Key)
			if err != nil {
				return err
			}
			if ok {
				continue
			}
		}
		if err := st.RemoveFile(c.Name); err != nil {
			return fmt.Errorf("удаление %s: %w", c.Name, err)
		}
		removed = append(removed, c.Name)
	}
	if dry {
		fmt.Printf("аватары (проверка): к удалению файлов без учётки: %d\n", len(removed))
		return nil
	}
	if len(removed) > 0 {
		det := map[string]any{"deleted": len(removed), "grace_hours": int(orphanGrace.Hours())}
		if len(removed) <= 100 {
			det["files"] = removed
		}
		if _, err := tx("viewer.avatar_gc", func(*db.Queries) (int64, int64, map[string]any, error) { return 1, 0, det, nil }); err != nil {
			return err
		}
	}
	fmt.Printf("аватары: удалено файлов без учётки (старше %s): %d\n", orphanGrace, len(removed))
	return nil
}

// avatarGCNow — «сейчас» для отсчёта возраста файла. AVATAR_GC_TEST_CLOCK_SHIFT (длительность ≥ 0) —
// только для интеграционного теста: ctime файла нельзя отодвинуть в прошлое, поэтому тест сдвигает часы
// вперёд. В юните обслуживания не задаётся (internal/deploytest это проверяет).
func avatarGCNow() (time.Time, error) {
	now := time.Now()
	v := os.Getenv("AVATAR_GC_TEST_CLOCK_SHIFT")
	if v == "" {
		return now, nil
	}
	d, err := time.ParseDuration(v)
	if err != nil || d < 0 {
		return now, errors.New("AVATAR_GC_TEST_CLOCK_SHIFT: длительность ≥ 0")
	}
	return now.Add(d), nil
}
