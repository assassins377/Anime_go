#!/usr/bin/env bash
# docker-entrypoint-initdb.d: только при первом создании тома. Для существующего тома — scripts/db/setup-roles.sh.
set -euo pipefail
export PGUSER="$POSTGRES_USER" PGDATABASE="$POSTGRES_DB"
bash /goanime-db/setup-roles.sh
