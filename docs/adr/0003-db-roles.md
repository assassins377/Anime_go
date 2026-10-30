# ADR 0003. Роли PostgreSQL по принципу минимальных привилегий

- **Статус:** принято
- **Дата:** 2026-10-30
- **Связано:** `docs/spec/architecture.md`, OWASP (Least Privilege, Database Security Cheat Sheet), `docs/runbooks/deploy-test-server.md`

## Контекст

До этого решения приложение, миграции и бэкапы работали под одним суперпользователем контейнера (`POSTGRES_USER`). Уязвимость в приложении (например, SQL-инъекция в обход sqlc) давала бы полный контроль над БД и файловой системой контейнера (`COPY ... PROGRAM`).

## Решение

Три роли:

| Роль | Атрибуты | Назначение |
|---|---|---|
| `POSTGRES_USER` (суперпользователь) | SUPERUSER | только создание ролей (`scripts/db/setup-roles.sh`), бэкап/восстановление, временные БД тестов |
| `goanime_migrator` | LOGIN, без SUPERUSER/CREATEDB/CREATEROLE/REPLICATION/BYPASSRLS | владелец схемы `public` и всех объектов; `cmd/migrate` (up/seed); CONNECT, CREATE (trusted-расширение pg_trgm), TEMPORARY на БД |
| `goanime_app` | LOGIN, NOINHERIT, без атрибутов, CONNECTION LIMIT 50, statement_timeout 5s | веб-приложение: CONNECT на БД, USAGE на схему, только гранты из миграций |

- `REVOKE ALL ON DATABASE / SCHEMA public FROM PUBLIC`; у `goanime_app` нет CREATE на схему и БД, нет TEMPORARY.
- Права приложения выдаются **явно в каждой миграции** (`GRANT ... TO goanime_app`). `ALTER DEFAULT PRIVILEGES FOR ROLE goanime_migrator` только отзывает права у PUBLIC (включая EXECUTE на функции) и ничего не выдаёт приложению автоматически.
- Сейчас приложение только читает: `SELECT` на 7 таблиц каталога; `goose_db_version` и последовательности — без прав.
- DSN раздельные: `APP_DATABASE_URL` (веб), `MIGRATE_DATABASE_URL` (только `cmd/migrate`, на сервере в `/opt/anime_go/.env.migrate`, root 600), `ADMIN_DATABASE_URL` (тесты/обслуживание). Веб-процесс не получает пароль владельца.
- `cmd/migrate`: разрушающие команды (down, reset, seed) свободны только в `APP_ENV=dev`. Вне dev нужны `--force` **и** `--confirm-env=<APP_ENV>` **и** `--confirm-db=<имя БД из MIGRATE_DATABASE_URL>` (для CI — `MIGRATE_CONFIRM_ENV`/`MIGRATE_CONFIRM_DB`); при `APP_ENV=prod|production` reset и seed запрещены всегда, down — одна версия с полным подтверждением. Под рантайм-ролью (`goanime_app` или DSN, равный `APP_DATABASE_URL`) отказ в любом окружении. Каждый разрушающий запуск пишет в stderr env, имя БД, роль БД, команду и пользователя ОС (без пароля). Логика — `internal/migrate/guard.go`, таблица тестов — `guard_test.go`.
- Вне `APP_ENV=dev` веб-приложение не стартует, если его роль — суперпользователь, имеет CREATEROLE/CREATEDB/BYPASSRLS, CREATE на схему/БД или владеет объектами схемы (`internal/dbrole`).

## Проверка

- `internal/db/migtest/privileges_test.go` (CI, обязательно): миграции под `goanime_migrator`; под `goanime_app` работают все запросы приложения, а DDL, TRUNCATE, записи в таблицы, доступ к `goose_db_version` и последовательностям отвергаются с 42501; `TestAppRoleCannotMigrate` — под `goanime_app` goose up/down/reset, seed, DROP TABLE/SCHEMA и TRUNCATE не проходят, версия схемы цела; полная матрица прав по **всем** таблицам и последовательностям совпадает с `expectedAppPrivs` — новая таблица без решения роняет тест.
- `scripts/db/inspect-privileges.sql` (`make db-privileges`) — отчёт о фактических правах на любой БД; в CI печатается после тестов.

## Последствия

- Новая миграция с таблицей: GRANT нужных прав (минимум; INSERT/UPDATE — с USAGE на последовательность, если есть identity и приложение вставляет) + строка в `expectedAppPrivs`.
- Down миграции 00003 удаляет pg_trgm; на сервере расширение создано суперпользователем, поэтому откат 00003 там требует суперпользователя (down вне dev и так запрещён).
- Пароль в `ALTER ROLE ... PASSWORD` проходит через сервер; если включён `log_statement=ddl/all`, он попадёт в лог PostgreSQL — по умолчанию выключено.
