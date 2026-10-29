#!/usr/bin/env bash
# Резервная копия БД: pg_dump -Fc из контейнера docker compose → backups/goanime-<UTC>.dump + .sha256.
# Использование: scripts/backup.sh [каталог]   (по умолчанию backups/, в .gitignore)
set -euo pipefail
cd "$(dirname "$0")/.."
set -a; [ -f .env ] && . ./.env; set +a
OUT=${1:-backups}
mkdir -p "$OUT"
TS=$(date -u +%Y%m%dT%H%M%SZ)
F="$OUT/goanime-$TS.dump"
docker compose exec -T db pg_dump -U "$POSTGRES_USER" -d "$POSTGRES_DB" -Fc --no-owner --no-privileges > "$F.part"
mv "$F.part" "$F"
( cd "$OUT" && sha256sum "$(basename "$F")" > "$(basename "$F").sha256" )
echo "$F ($(du -h "$F" | cut -f1))"
