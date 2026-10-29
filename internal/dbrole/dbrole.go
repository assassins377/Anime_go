// Package dbrole проверяет, что веб-приложение подключено к БД с минимальными правами
// (docs/adr/0003-db-roles.md): не суперпользователь, не владелец объектов схемы, без CREATE в схеме.
package dbrole

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"
)

// Querier — подмножество pgxpool.Pool / pgx.Conn.
type Querier interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}

// CheckLeastPrivilege возвращает ошибку, если текущая роль подключения шире рантайм-роли.
// Имя роли и DSN в ошибку не попадают.
func CheckLeastPrivilege(ctx context.Context, q Querier) error {
	var super, createRole, createDB, bypassRLS, schemaCreate, dbCreate bool
	var owned int
	err := q.QueryRow(ctx, `
SELECT r.rolsuper, r.rolcreaterole, r.rolcreatedb, r.rolbypassrls,
       has_schema_privilege(current_user, 'public', 'CREATE'),
       has_database_privilege(current_user, current_database(), 'CREATE'),
       (SELECT count(*) FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace
         WHERE n.nspname = 'public' AND pg_has_role(current_user, c.relowner, 'USAGE'))
       + (SELECT count(*) FROM pg_namespace WHERE nspname = 'public' AND pg_has_role(current_user, nspowner, 'USAGE'))
FROM pg_roles r WHERE r.rolname = current_user`).Scan(&super, &createRole, &createDB, &bypassRLS, &schemaCreate, &dbCreate, &owned)
	if err != nil {
		return fmt.Errorf("dbrole: проверка прав: %w", err)
	}
	switch {
	case super:
		return fmt.Errorf("dbrole: приложение подключено суперпользователем")
	case createRole || createDB || bypassRLS:
		return fmt.Errorf("dbrole: у роли приложения есть CREATEROLE/CREATEDB/BYPASSRLS")
	case schemaCreate || dbCreate:
		return fmt.Errorf("dbrole: у роли приложения есть CREATE на схему или БД")
	case owned > 0:
		return fmt.Errorf("dbrole: роль приложения владеет объектами схемы public (%d)", owned)
	}
	return nil
}
