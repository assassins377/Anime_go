#!/usr/bin/env bash
# Тестовое восстановление: копия → отдельная временная БД с уникальным именем на запуск
# (goanime_restore_test_<utc>_<pid>_<hex>), проверка sha256,
# набор таблиц public (из живой схемы, без жёсткого списка) совпадает, по каждой таблице —
# число строк и md5 содержимого; версия схемы goose; постеры: архив <копия>.posters.tar.gz рядом с дампом
# (sha256, читаемость) содержит файл для каждого anime.poster_key копии; smoke приложения на копии.
# Использование: scripts/restore-test.sh [файл.dump]
#   без аргумента — свежая копия во временный каталог (удаляется после проверки);
#   с аргументом — проверяется указанный файл (не удаляется).
# Окружение: RESTORE_SMOKE=0 — без smoke; RESTORE_TEST_FAIL_AT=restore — намеренный сбой после
# создания временной БД (проверка уборки). Процесс smoke, бинарник и временный дамп удаляются
# при любом выходе (EXIT/INT/TERM/ERR), уборка идемпотентна. Удаляется только БД, созданная
# этим процессом (CREATED=1 после успешного CREATE); чужую или существующую БД скрипт не трогает:
# CREATE без предварительного DROP падает, если имя занято. Параллельные запуски не пересекаются.
set -euo pipefail
cd "$(dirname "$0")/.."
set -a; [ -f .env ] && . ./.env; set +a
T="goanime_restore_test_$(date -u +%Y%m%dt%H%M%Sz)_$$_$(od -An -N4 -tx1 /dev/urandom | tr -d ' \n')"
[[ "$T" =~ ^[a-z0-9_]{1,63}$ ]] || { echo "restore-test: недопустимое имя БД $T" >&2; exit 1; }
CREATED=0
PSQL=(docker compose exec -T db psql -U "$POSTGRES_USER" -X -q -v ON_ERROR_STOP=1)
TMPD="" pid="" WEB_TMP="" cleaned=0
cleanup() {
  [ "$cleaned" = 1 ] && return 0
  cleaned=1
  # Без set +e: из ERR-обработчика он отключил бы errexit для всего скрипта.
  if [ -n "$pid" ]; then kill "$pid" 2>/dev/null || true; wait "$pid" 2>/dev/null || true; fi
  if [ "$CREATED" = 1 ]; then
    "${PSQL[@]}" -d postgres -c "DROP DATABASE IF EXISTS $T WITH (FORCE)" </dev/null >/dev/null 2>&1 ||
      echo "restore-test: ВНИМАНИЕ: не удалось удалить $T" >&2
  fi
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
# Без DROP перед CREATE: занятое имя — ошибка, чужая БД не удаляется.
"${PSQL[@]}" -d postgres -c "CREATE DATABASE $T"
CREATED=1
echo "временная БД: $T"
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

# Постеры (ADR 0008): каждый poster_key копии — файл <key>.webp (или <key>.jpg до перехода на WebP) в архиве рядом с дампом.
PA="${F%.dump}.posters.tar.gz"
mapfile -t PKEYS < <("${PSQL[@]}" -d "$T" -tA -c "SELECT poster_key FROM anime WHERE poster_key IS NOT NULL ORDER BY 1" 2>/dev/null | grep -v '^$' || true)
if [ -f "$PA" ]; then
  if ( cd "$(dirname "$PA")" && sha256sum -c "$(basename "$PA").sha256" ) && PFILES=$(tar -tzf "$PA"); then
    miss=0
    for k in "${PKEYS[@]}"; do [ -z "$k" ] && continue; printf '%s\n' "$PFILES" | grep -qxE -- "\./$k\.(webp|jpg)" || { echo "постер $k нет в архиве"; miss=1; }; done
    echo "постеры: в БД ${#PKEYS[@]}, файлов в архиве $(printf '%s\n' "$PFILES" | grep -cE '\.(webp|jpg)$' || true) $([ $miss = 0 ] && echo OK || echo РАЗЛИЧИЕ)"
    [ $miss = 0 ] || fail=1
  else echo "постеры: архив повреждён ($PA)"; fail=1; fi
elif [ "${#PKEYS[@]}" -gt 0 ]; then
  echo "постеры: в БД ${#PKEYS[@]}, архива $PA нет — копия неполная"; fail=1
fi

if [ "${RESTORE_SMOKE:-1}" = 1 ]; then
  # Smoke: приложение на копии (свободный порт из 18081–18999 — параллельные запуски не делят порт),
  # /readyz и каталог. Без go — готовый bin/web (сервер).
  PORT=""
  for _ in $(seq 1 50); do
    p=$(( 18081 + RANDOM % 919 ))
    if ! (exec 3<>"/dev/tcp/127.0.0.1/$p") 2>/dev/null; then PORT=$p; break; fi
  done
  [ -n "$PORT" ] || { echo "restore-test: нет свободного порта для smoke" >&2; exit 1; }
  RESTORE_URL="postgres://$POSTGRES_USER:$POSTGRES_PASSWORD@127.0.0.1:${POSTGRES_PORT:-5433}/$T?sslmode=disable"
  if command -v go >/dev/null 2>&1; then
    WEB_TMP=$(mktemp /tmp/goanime-web-restore-XXXXXX); go build -o "$WEB_TMP" ./cmd/web; WEB=$WEB_TMP
  else WEB=./bin/web; fi
  APP_ENV=dev APP_ADDR=127.0.0.1:$PORT APP_DATABASE_URL="$RESTORE_URL" "$WEB" >"/tmp/goanime-restore-$T.log" 2>&1 &
  pid=$!
  for _ in $(seq 1 50); do curl -fs "http://127.0.0.1:$PORT/livez" >/dev/null && break; sleep 0.2; done
  # Порт мог занять параллельный запуск: отвечать должен наш процесс.
  kill -0 "$pid" 2>/dev/null || { echo "restore-test: smoke-процесс завершился (см. /tmp/goanime-restore-$T.log)" >&2; fail=1; }
  r=$(curl -s -o /dev/null -w '%{http_code}' "http://127.0.0.1:$PORT/readyz" || true)
  c=$(curl -s -b age_ok=v1 "http://127.0.0.1:$PORT/catalog" | grep -o 'Найдено: [0-9]*' || true)
  echo "smoke: /readyz $r, каталог «$c»"
  [ "$r" = 200 ] && [ -n "$c" ] || fail=1
fi
echo "длительность: $(( $(date +%s) - start )) с"
[ $fail -eq 0 ] && echo "restore-test: OK" || { echo "restore-test: ОШИБКА"; exit 1; }
