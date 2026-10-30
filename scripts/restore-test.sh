#!/usr/bin/env bash
# Тестовое восстановление: копия → отдельная БД goanime_restore_test, проверка sha256,
# набор таблиц public (из живой схемы, без жёсткого списка) совпадает, по каждой таблице —
# число строк и md5 содержимого; версия схемы goose; smoke приложения на копии.
# Использование: scripts/restore-test.sh [файл.dump]
#   без аргумента — свежая копия во временный каталог (удаляется после проверки);
#   с аргументом — проверяется указанный файл (не удаляется).
# Окружение: RESTORE_SMOKE=0 — без smoke; RESTORE_TEST_FAIL_AT=restore — намеренный сбой после
# создания временной БД (проверка уборки). Временная БД, процесс smoke, бинарник и временный
# дамп удаляются при любом выходе (EXIT/INT/TERM/ERR), уборка идемпотентна.
set -euo pipefail
cd "$(dirname "$0")/.."
set -a; [ -f .env ] && . ./.env; set +a
T=goanime_restore_test
PSQL=(docker compose exec -T db psql -U "$POSTGRES_USER" -X -q -v ON_ERROR_STOP=1)
TMPD="" pid="" WEB_TMP="" cleaned=0
cleanup() {
  [ "$cleaned" = 1 ] && return 0
  cleaned=1
  # Без set +e: из ERR-обработчика он отключил бы errexit для всего скрипта.
  if [ -n "$pid" ]; then kill "$pid" 2>/dev/null || true; wait "$pid" 2>/dev/null || true; fi
  "${PSQL[@]}" -d postgres -c "DROP DATABASE IF EXISTS $T WITH (FORCE)" </dev/null >/dev/null 2>&1 ||
    echo "restore-test: ВНИМАНИЕ: не удалось удалить $T" >&2
  if [ -n "$WEB_TMP" ]; then rm -f -- "$WEB_TMP" || true; fi
  if [ -n "$TMPD" ]; then rm -rf -- "$TMPD" || true; fi
  return 0
}
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM
trap 'exit 1' ERR  # уборка — в обработчике EXIT

if [ $# -ge 1 ]; then F=$1; else
  TMPD=$(mktemp -d /tmp/goanime-restore-XXXXXX)
  BACKUP_KEEP=0 scripts/backup.sh "$TMPD" >/dev/null
  F=$(ls -1 "$TMPD"/goanime-*.dump)
fi
start=$(date +%s)
( cd "$(dirname "$F")" && sha256sum -c "$(basename "$F").sha256" )
"${PSQL[@]}" -d postgres -c "DROP DATABASE IF EXISTS $T WITH (FORCE)" -c "CREATE DATABASE $T"
[ "${RESTORE_TEST_FAIL_AT:-}" = restore ] && { echo "restore-test: намеренный сбой (RESTORE_TEST_FAIL_AT=restore)" >&2; exit 1; }
docker compose exec -T db pg_restore -U "$POSTGRES_USER" -d "$T" --no-owner --no-privileges --exit-on-error < "$F"

tables() { "${PSQL[@]}" -d "$1" -tA -c "SELECT tablename FROM pg_tables WHERE schemaname = 'public' ORDER BY 1"; }
mapfile -t SRC_TABLES < <(tables "$POSTGRES_DB")
mapfile -t DST_TABLES < <(tables "$T")
fail=0
if [ "${#SRC_TABLES[@]}" -eq 0 ]; then echo "restore-test: в источнике нет таблиц public" >&2; exit 1; fi
if [ "${SRC_TABLES[*]}" != "${DST_TABLES[*]}" ]; then
  echo "набор таблиц различается:"; diff <(printf '%s\n' "${SRC_TABLES[@]}") <(printf '%s\n' "${DST_TABLES[@]}") || true
  fail=1
fi
# Число строк и md5 содержимого (строки упорядочены по тексту — порядок не зависит от физического размещения).
sig() { "${PSQL[@]}" -d "$1" -tA -c "SELECT count(*) || ' ' || md5(coalesce(string_agg(t::text, E'\n' ORDER BY t::text), '')) FROM public.\"$2\" t"; }
for tbl in "${SRC_TABLES[@]}"; do
  src=$(sig "$POSTGRES_DB" "$tbl")
  dst=$(sig "$T" "$tbl" 2>/dev/null || echo "нет")
  printf "%-18s источник %-40s копия %-40s %s\n" "$tbl" "$src" "$dst" "$([ "$src" = "$dst" ] && echo OK || echo РАЗЛИЧИЕ)"
  [ "$src" = "$dst" ] || fail=1
done
ver=$("${PSQL[@]}" -d "$T" -tA -c "SELECT max(version_id) FROM goose_db_version WHERE is_applied")
echo "версия схемы в копии: $ver"

if [ "${RESTORE_SMOKE:-1}" = 1 ]; then
  # Smoke: приложение на копии (отдельный порт), /readyz и каталог. Без go — готовый bin/web (сервер).
  PORT=18081
  RESTORE_URL="postgres://$POSTGRES_USER:$POSTGRES_PASSWORD@127.0.0.1:${POSTGRES_PORT:-5433}/$T?sslmode=disable"
  if command -v go >/dev/null 2>&1; then
    WEB_TMP=$(mktemp /tmp/goanime-web-restore-XXXXXX); go build -o "$WEB_TMP" ./cmd/web; WEB=$WEB_TMP
  else WEB=./bin/web; fi
  APP_ENV=dev APP_ADDR=127.0.0.1:$PORT APP_DATABASE_URL="$RESTORE_URL" "$WEB" >/tmp/goanime-restore.log 2>&1 &
  pid=$!
  for _ in $(seq 1 50); do curl -fs "http://127.0.0.1:$PORT/livez" >/dev/null && break; sleep 0.2; done
  r=$(curl -s -o /dev/null -w '%{http_code}' "http://127.0.0.1:$PORT/readyz" || true)
  c=$(curl -s -b age_ok=v1 "http://127.0.0.1:$PORT/catalog" | grep -o 'Найдено: [0-9]*' || true)
  echo "smoke: /readyz $r, каталог «$c»"
  [ "$r" = 200 ] && [ -n "$c" ] || fail=1
fi
echo "длительность: $(( $(date +%s) - start )) с"
[ $fail -eq 0 ] && echo "restore-test: OK" || { echo "restore-test: ОШИБКА"; exit 1; }
