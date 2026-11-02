#!/usr/bin/env bash
# Создаёт/обновляет роли goanime_migrator, goanime_app и goanime_worker (scripts/db/roles.sql) и задаёт пароли.
# WORKER_DB_PASSWORD необязателен: без него роль воркера есть, но войти под ней нельзя (ADR 0011).
# Запуск от суперпользователя. Пароли — из окружения, в argv и лог не попадают.
#   ADMIN_DATABASE_URL=postgres://postgres-superuser@host/db MIGRATOR_DB_PASSWORD=... APP_DB_PASSWORD=... scripts/db/setup-roles.sh
# Без ADMIN_DATABASE_URL psql берёт стандартные PG*-переменные (например, внутри контейнера).
set -euo pipefail
DIR=$(cd "$(dirname "$0")" && pwd)
: "${MIGRATOR_DB_PASSWORD:?задайте MIGRATOR_DB_PASSWORD}"
: "${APP_DB_PASSWORD:?задайте APP_DB_PASSWORD}"
[ "$MIGRATOR_DB_PASSWORD" != "$APP_DB_PASSWORD" ] || { echo "пароли ролей должны различаться" >&2; exit 1; }
WORKER_DB_PASSWORD=${WORKER_DB_PASSWORD:-}
if [ -n "$WORKER_DB_PASSWORD" ] && { [ "$WORKER_DB_PASSWORD" = "$APP_DB_PASSWORD" ] || [ "$WORKER_DB_PASSWORD" = "$MIGRATOR_DB_PASSWORD" ]; }; then
  echo "пароли ролей должны различаться" >&2; exit 1
fi
PSQL=(psql -X -v ON_ERROR_STOP=1 -q)
[ -n "${ADMIN_DATABASE_URL:-}" ] && PSQL+=("$ADMIN_DATABASE_URL")
"${PSQL[@]}" -f "$DIR/roles.sql"
# Пароли из окружения через \getenv (не в argv), :'v' экранирует; шифрование SCRAM на сервере.
export MIGRATOR_DB_PASSWORD APP_DB_PASSWORD WORKER_DB_PASSWORD
"${PSQL[@]}" <<'SQL'
\getenv mp MIGRATOR_DB_PASSWORD
\getenv ap APP_DB_PASSWORD
\getenv wp WORKER_DB_PASSWORD
SET password_encryption = 'scram-sha-256';
ALTER ROLE goanime_migrator PASSWORD :'mp';
ALTER ROLE goanime_app PASSWORD :'ap';
SELECT :'wp' <> '' AS has_wp \gset
\if :has_wp
ALTER ROLE goanime_worker PASSWORD :'wp';
\endif
SQL
echo "роли goanime_migrator, goanime_app и goanime_worker готовы"
