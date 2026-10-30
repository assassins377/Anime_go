#!/usr/bin/env bash
# docker-entrypoint-initdb.d: только при первом создании тома. Для существующего тома — scripts/db/setup-roles.sh.
set -euo pipefail
# Пароли ролей не заданы в окружении контейнера - пропуск, роли создаст scripts/db/setup-roles.sh.
if [ -z "${MIGRATOR_DB_PASSWORD:-}" ] || [ -z "${APP_DB_PASSWORD:-}" ]; then echo "10-roles.sh: пропуск" >&2; exit 0; fi
export PGUSER="$POSTGRES_USER" PGDATABASE="$POSTGRES_DB"
bash /goanime-db/setup-roles.sh
