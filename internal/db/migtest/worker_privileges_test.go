package migtest

import (
	"context"
	"sort"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"goanime/internal/dbrole"
)

const workerRole = "goanime_worker"

// TestWorkerPrivilegeMatrix — роль media-worker (ADR 0011): права только на очередь и исходники,
// по колонкам; ни каталога, ни пользователей, ни журнала. Новый объект схемы без решения роняет тест.
func TestWorkerPrivilegeMatrix(t *testing.T) {
	ctx := context.Background()
	url := migratedAsOwner(t)
	pool, err := pgxpool.New(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()

	var super, createRole, createDB, repl, bypass, inherit bool
	var connLimit int
	if err := pool.QueryRow(ctx, `SELECT rolsuper, rolcreaterole, rolcreatedb, rolreplication, rolbypassrls, rolinherit, rolconnlimit
		FROM pg_roles WHERE rolname = $1`, workerRole).Scan(&super, &createRole, &createDB, &repl, &bypass, &inherit, &connLimit); err != nil {
		t.Fatalf("роль %s: %v (scripts/db/roles.sql)", workerRole, err)
	}
	if super || createRole || createDB || repl || bypass || inherit || connLimit != 5 {
		t.Fatalf("%s: super=%v createrole=%v createdb=%v replication=%v bypassrls=%v inherit=%v connlimit=%d",
			workerRole, super, createRole, createDB, repl, bypass, inherit, connLimit)
	}

	// Права на уровне таблиц и колонок: объект → отсортированный список «привилегия» или «привилегия(колонка)».
	rows, err := pool.Query(ctx, `
SELECT c.relname, p.priv
FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace
CROSS JOIN unnest(ARRAY['SELECT','INSERT','UPDATE','DELETE','TRUNCATE','REFERENCES','TRIGGER']) AS p(priv)
WHERE n.nspname = 'public' AND c.relkind IN ('r','p','v','m','f') AND has_table_privilege($1, c.oid, p.priv)
  AND NOT EXISTS (SELECT 1 FROM pg_depend d WHERE d.objid = c.oid AND d.deptype = 'e')
UNION ALL
SELECT c.relname, p.priv || '(' || a.attname || ')'
FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace
JOIN pg_attribute a ON a.attrelid = c.oid AND a.attnum > 0 AND NOT a.attisdropped
CROSS JOIN unnest(ARRAY['SELECT','INSERT','UPDATE','REFERENCES']) AS p(priv)
WHERE n.nspname = 'public' AND c.relkind IN ('r','p') AND has_column_privilege($1, c.oid, a.attnum, p.priv)
  AND NOT has_table_privilege($1, c.oid, p.priv)
UNION ALL
SELECT c.relname, 'USAGE' FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace
WHERE n.nspname = 'public' AND CASE WHEN c.relkind = 'S' THEN has_sequence_privilege($1, c.oid, 'USAGE') ELSE false END`, workerRole)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string][]string{}
	for rows.Next() {
		var rel, priv string
		if err := rows.Scan(&rel, &priv); err != nil {
			t.Fatal(err)
		}
		got[rel] = append(got[rel], priv)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	want := map[string]string{
		"media_jobs": "SELECT,UPDATE(attempts),UPDATE(finished_at),UPDATE(last_error),UPDATE(locked_by)," +
			"UPDATE(locked_until),UPDATE(run_after),UPDATE(state),UPDATE(updated_at)",
		"media_sources": "SELECT(container),SELECT(hls_key),SELECT(id),SELECT(size_bytes),SELECT(storage_key)," +
			"UPDATE(hls_at),UPDATE(hls_bytes),UPDATE(hls_key),UPDATE(hls_profiles),UPDATE(probe)",
	}
	keys := map[string]bool{}
	for k := range got {
		keys[k] = true
	}
	for k := range want {
		keys[k] = true
	}
	for k := range keys {
		sort.Strings(got[k])
		if have := strings.Join(got[k], ","); have != want[k] {
			t.Errorf("%s: права %s = %q, ожидалось %q", k, workerRole, have, want[k])
		}
	}
}

// TestWorkerRoleRuntime — под ролью воркера работает только очередь; остальное — ошибка прав.
func TestWorkerRoleRuntime(t *testing.T) {
	ctx := context.Background()
	url := migratedAsOwner(t)
	pool, err := pgxpool.New(ctx, asRole(t, url, workerRole))
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	if err := dbrole.CheckLeastPrivilege(ctx, pool); err != nil {
		t.Fatalf("роль воркера не прошла проверку минимальных прав: %v", err)
	}
	for _, sql := range []string{
		`SELECT id, storage_key, size_bytes, container FROM media_sources`,
		`SELECT id FROM media_jobs WHERE state = 'queued' FOR UPDATE SKIP LOCKED`,
		`UPDATE media_jobs SET locked_until = now() WHERE false`,
		`UPDATE media_sources SET probe = NULL WHERE id = 0`,
		`UPDATE media_sources SET hls_key = NULL, hls_profiles = NULL, hls_bytes = NULL, hls_at = NULL WHERE id = 0`,
		`SELECT media_enqueue_hls(0)`, // ставит только hls и только после успешной проверки (00014)
	} {
		if _, err := pool.Exec(ctx, sql); err != nil {
			t.Errorf("под %s не выполнилось нужное: %s: %v", workerRole, sql, err)
		}
	}
	for _, sql := range []string{
		`SELECT * FROM media_sources`, // episode_id, created_at — не нужны воркеру
		`SELECT 1 FROM anime`, `SELECT 1 FROM episodes`, `SELECT 1 FROM admin_users`, `SELECT 1 FROM admin_sessions`,
		`SELECT 1 FROM admin_audit_log`, `INSERT INTO admin_audit_log (actor, action) VALUES ('w', 'x.y')`,
		`INSERT INTO media_jobs (kind, source_id) VALUES ('probe', 1)`, `DELETE FROM media_jobs`,
		`UPDATE media_jobs SET kind = 'probe'`, `UPDATE media_jobs SET source_id = 1`,
		`UPDATE media_sources SET storage_key = storage_key`, `DELETE FROM media_sources`, `TRUNCATE media_jobs`,
		`CREATE TABLE evil (id int)`, `CREATE TEMP TABLE evil_tmp (id int)`,
	} {
		tx, err := pool.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		_, err = tx.Exec(ctx, sql)
		_ = tx.Rollback(ctx)
		if err == nil {
			t.Errorf("под %s выполнилось запрещённое: %s", workerRole, sql)
		} else if !strings.Contains(err.Error(), "42501") && !strings.Contains(err.Error(), "permission denied") {
			t.Errorf("%s: ожидалась ошибка прав (42501), получено %v", sql, err)
		}
	}
}
