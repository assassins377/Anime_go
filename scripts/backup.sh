#!/usr/bin/env bash
# Резервная копия БД: pg_dump -Fc из контейнера docker compose → backups/goanime-<UTC>.dump + .sha256.
# Использование: scripts/backup.sh [каталог]   (по умолчанию backups/, в .gitignore)
# Ротация: хранится BACKUP_KEEP последних копий (по умолчанию 7); 0 — не удалять.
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
KEEP=${BACKUP_KEEP:-7}
case "$KEEP" in ''|*[!0-9]*) echo "BACKUP_KEEP должен быть числом" >&2; exit 1;; esac
if [ "$KEEP" -gt 0 ]; then
  ls -1t "$OUT"/goanime-*.dump 2>/dev/null | tail -n +"$((KEEP + 1))" | while read -r old; do
    rm -f -- "$old" "$old.sha256"; echo "ротация: удалена $old"
  done
fi
