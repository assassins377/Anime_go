#!/usr/bin/env bash
# Тестовое восстановление: копия → отдельная БД goanime_restore_test, проверка контрольной суммы,
# сравнение количества строк с источником, версия схемы goose, smoke-тест приложения на копии.
# Использование: scripts/restore-test.sh [файл.dump]
#   без аргумента — делает свежую копию во временный каталог и удаляет её после проверки;
#   с аргументом — проверяет указанный файл (не удаляет его).
set -euo pipefail
cd "$(dirname "$0")/.."
set -a; [ -f .env ] && . ./.env; set +a
TMPD=""
if [ $# -ge 1 ]; then F=$1; else
  TMPD=$(mktemp -d /tmp/goanime-restore-XXXXXX)
  BACKUP_KEEP=0 scripts/backup.sh "$TMPD" >/dev/null
  F=$(ls -1 "$TMPD"/goanime-*.dump)
fi
cleanup_dump() { [ -n "$TMPD" ] && rm -rf -- "$TMPD"; }
T=goanime_restore_test
PSQL=(docker compose exec -T db psql -U "$POSTGRES_USER" -X -q -v ON_ERROR_STOP=1)
trap cleanup_dump EXIT
start=$(date +%s)
( cd "$(dirname "$F")" && sha256sum -c "$(basename "$F").sha256" )
"${PSQL[@]}" -d postgres -c "DROP DATABASE IF EXISTS $T WITH (FORCE)" -c "CREATE DATABASE $T"
docker compose exec -T db pg_restore -U "$POSTGRES_USER" -d "$T" --no-owner --no-privileges --exit-on-error < "$F"
fail=0
for tbl in genres studios anime anime_genres anime_studios episodes goose_db_version; do
  src=$("${PSQL[@]}" -d "$POSTGRES_DB" -tA -c "SELECT count(*) FROM $tbl")
  dst=$("${PSQL[@]}" -d "$T" -tA -c "SELECT count(*) FROM $tbl")
  printf "%-16s источник %-6s копия %-6s %s\n" "$tbl" "$src" "$dst" "$([ "$src" = "$dst" ] && echo OK || echo РАЗЛИЧИЕ)"
  [ "$src" = "$dst" ] || fail=1
done
ver=$("${PSQL[@]}" -d "$T" -tA -c "SELECT max(version_id) FROM goose_db_version WHERE is_applied")
echo "версия схемы в копии: $ver"
# Smoke: приложение на копии (отдельный порт), /readyz и каталог.
PORT=18081
RESTORE_URL="postgres://$POSTGRES_USER:$POSTGRES_PASSWORD@127.0.0.1:${POSTGRES_PORT:-5433}/$T?sslmode=disable"
go build -o bin/web-restore ./cmd/web
APP_ENV=dev APP_ADDR=127.0.0.1:$PORT APP_DATABASE_URL="$RESTORE_URL" ./bin/web-restore >/tmp/goanime-restore.log 2>&1 &
pid=$!
trap 'kill $pid 2>/dev/null || true; rm -f bin/web-restore; cleanup_dump' EXIT
for _ in $(seq 1 30); do curl -fs "http://127.0.0.1:$PORT/livez" >/dev/null && break; sleep 0.2; done
r=$(curl -s -o /dev/null -w '%{http_code}' "http://127.0.0.1:$PORT/readyz")
c=$(curl -s -b age_ok=v1 "http://127.0.0.1:$PORT/catalog" | grep -o 'Найдено: [0-9]*' || true)
echo "smoke: /readyz $r, каталог «$c»"
[ "$r" = 200 ] && [ -n "$c" ] || fail=1
"${PSQL[@]}" -d postgres -c "DROP DATABASE IF EXISTS $T WITH (FORCE)"
echo "длительность: $(( $(date +%s) - start )) с"
[ $fail -eq 0 ] && echo "restore-test: OK" || { echo "restore-test: ОШИБКА"; exit 1; }
