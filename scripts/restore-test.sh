#!/usr/bin/env bash
# Тестовое восстановление: копия → отдельная временная БД с уникальным именем на запуск
# (goanime_restore_test_<utc>_<pid>_<hex>), проверка sha256,
# набор таблиц public (из живой схемы, без жёсткого списка) совпадает, по каждой таблице —
# число строк и md5 содержимого (у таблиц с триггером *_append_only — срез живых строк
# по id <= max(id) копии и проверка, что строки источника с меткой времени строго раньше
# метки дампа goanime-YYYYMMDDTHHMMSSZ есть в копии; рост журнала после дампа не ошибка);
# версия схемы goose; постеры: архив <копия>.posters.tar.gz рядом с дампом
# (sha256, читаемость) содержит файл для каждого anime.poster_key копии; видео: архив <копия>.media.tar
# распаковывается в новый временный каталог, sha256 каждого файла сверяется с описью, для каждой строки
# media_sources копии есть исходник sources/<storage_key>, для каждого hls_key — hls/<key>/master.m3u8 и все
# плейлисты, init и сегменты, на которые он ссылается; smoke приложения на копии.
# Использование: scripts/restore-test.sh [файл.dump]
#   без аргумента — свежая копия во временный каталог (удаляется после проверки);
#   с аргументом — проверяется указанный файл (не удаляется).
# Окружение: RESTORE_SMOKE=0 — без smoke; RESTORE_TEST_FAIL_AT=restore — намеренный сбой после
# создания временной БД (проверка уборки). Для smoke второй bin/web получает свободный APP_ADDR,
# пустой APP_METRICS_ADDR (метрики выключены, не занимают 127.0.0.1:9101 живого сервиса)
# и пустые APP_MAIL / APP_SMTP_* / APP_MAIL_FROM / APP_MAIL_OUTBOX (почта выключена: иначе
# из .env наследуется APP_SMTP_USER без APP_SMTP_PASSWORD из unit-файла и процесс не стартует).
# RESTORE_TMPDIR (иначе BACKUP_TMPDIR) — каталог для
# крупных временных файлов (распаковка media.tar, временная копия без аргумента, бинарник smoke):
# с аргументом по умолчанию <каталог дампа>/.tmp, без аргумента — <репозиторий>/backups/.tmp
# (на srv177: /opt/anime_go/backups/.tmp). Права 0700; не /tmp (на srv177 это tmpfs ~445 МБ,
# а media.tar уже ~340 МБ). Подкаталоги запуска удаляются при выходе, сам .tmp и чужие файлы
# в нём не трогаются (ротация бэкапа .tmp тоже не трогает). Процесс smoke, бинарник и временный
# дамп удаляются при любом выходе (EXIT/INT/TERM/ERR), уборка идемпотентна. Удаляется только БД,
# созданная этим процессом (CREATED=1 после успешного CREATE); чужую или существующую БД скрипт
# не трогает: CREATE без предварительного DROP падает, если имя занято. Параллельные запуски
# не пересекаются.
set -euo pipefail
SCRIPT_DIR=$(cd "$(dirname "$0")" && pwd)
cd "$SCRIPT_DIR/.."
set -a; [ -f .env ] && . ./.env; set +a
# Ключ подписи age_ok — в root-only файле (не в .env). Значение не печатаем.
AGE_ENV_FILE=${AGE_ENV_FILE:-/root/goanime-age.env}
if [ -f "$AGE_ENV_FILE" ]; then
  set -a
  # shellcheck disable=SC1090
  . "$AGE_ENV_FILE"
  set +a
fi
T="goanime_restore_test_$(date -u +%Y%m%dt%H%M%Sz)_$$_$(od -An -N4 -tx1 /dev/urandom | tr -d ' \n')"
[[ "$T" =~ ^[a-z0-9_]{1,63}$ ]] || { echo "restore-test: недопустимое имя БД $T" >&2; exit 1; }
CREATED=0
PSQL=(docker compose exec -T db psql -U "$POSTGRES_USER" -X -q -v ON_ERROR_STOP=1)
TMPD="" pid="" WEB_TMP="" WEB_LOG="" MEDIA_TMP="" STAGE="" cleaned=0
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
  if [ -n "$WEB_LOG" ]; then rm -f -- "$WEB_LOG" || true; fi
  if [ -n "$MEDIA_TMP" ]; then rm -rf -- "$MEDIA_TMP" || true; fi
  if [ -n "$TMPD" ]; then rm -rf -- "$TMPD" || true; fi
  return 0
}
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM
trap 'exit 1' ERR  # уборка — в обработчике EXIT

# Крупные временные каталоги — на диск, не в /tmp (на srv177 /tmp — tmpfs ~445 МБ).
# RESTORE_TMPDIR, иначе BACKUP_TMPDIR, иначе <каталог дампа>/.tmp или <репозиторий>/backups/.tmp.
restore_stage_root() {
  local root
  if [ -n "${RESTORE_TMPDIR:-}" ]; then
    root=$RESTORE_TMPDIR
  elif [ -n "${BACKUP_TMPDIR:-}" ]; then
    root=$BACKUP_TMPDIR
  elif [ -n "${1:-}" ]; then
    root="$(cd "$(dirname "$1")" && pwd)/.tmp"
  else
    root="$(pwd)/backups/.tmp"
  fi
  mkdir -p "$root"
  chmod 700 "$root"
  (cd "$root" && pwd)
}

if [ $# -ge 1 ]; then
  F=$1
  STAGE=$(restore_stage_root "$F")
else
  STAGE=$(restore_stage_root)
  TMPD=$(mktemp -d "$STAGE/goanime-restore-XXXXXX")
  # Временная копия — не настоящий бэкап: состояние для метрик (ADR 0028) пишется во временный каталог.
  BACKUP_STATUS_FILE="$TMPD/goanime_backup.prom" BACKUP_KEEP=0 scripts/backup.sh "$TMPD" >/dev/null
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

# Метка дампа из имени goanime-YYYYMMDDTHHMMSSZ.dump (UTC, как в backup.sh / run-restore-test.sh).
# Без такой метки сверка полная (осторожный режим: ложный провал возможнее, пропуск дырки — нет).
dump_ts=""
base=$(basename "$F" .dump)
if [[ "$base" =~ ^goanime-([0-9]{8}T[0-9]{6}Z)$ ]]; then
  _ts="${BASH_REMATCH[1]}"
  dump_ts="${_ts:0:4}-${_ts:4:2}-${_ts:6:2} ${_ts:9:2}:${_ts:11:2}:${_ts:13:2}+00"
fi

# Таблицы «только дополняются»: триггер с функцией *append_only* и колонки id + at/created_at
# (иначе первая timestamptz/timestamp). Имена не зашиты — новый такой журнал подхватится сам.
ident_ok() { [[ "$1" =~ ^[a-z0-9_]+$ ]]; }
append_meta() {
  "${PSQL[@]}" -d "$1" -tA -c "
    SELECT c.relname || E'\t' ||
           COALESCE((SELECT a.attname FROM pg_attribute a JOIN pg_type typ ON typ.oid = a.atttypid
                     WHERE a.attrelid = c.oid AND a.attnum > 0 AND NOT a.attisdropped
                       AND typ.typname IN ('int2','int4','int8') AND a.attname = 'id' LIMIT 1), '') || E'\t' ||
           COALESCE(
             (SELECT a.attname FROM pg_attribute a JOIN pg_type typ ON typ.oid = a.atttypid
              WHERE a.attrelid = c.oid AND a.attnum > 0 AND NOT a.attisdropped
                AND typ.typname IN ('timestamptz','timestamp') AND a.attname IN ('at','created_at')
              ORDER BY CASE a.attname WHEN 'at' THEN 0 WHEN 'created_at' THEN 1 END LIMIT 1),
             (SELECT a.attname FROM pg_attribute a JOIN pg_type typ ON typ.oid = a.atttypid
              WHERE a.attrelid = c.oid AND a.attnum > 0 AND NOT a.attisdropped
                AND typ.typname IN ('timestamptz','timestamp') ORDER BY a.attnum LIMIT 1),
             '')
    FROM pg_class c
    JOIN pg_namespace n ON n.oid = c.relnamespace
    WHERE n.nspname = 'public' AND c.relkind = 'r'
      AND EXISTS (
        SELECT 1 FROM pg_trigger t
        JOIN pg_proc p ON p.oid = t.tgfoid
        WHERE t.tgrelid = c.oid AND NOT t.tgisinternal
          AND p.proname LIKE '%append_only%'
      )
    ORDER BY 1
    -- restore_test_append_only
  "
}
append_cols() {
  printf '%s\n' "$APPEND_META" | awk -F'\t' -v t="$1" '$1==t && $2!="" && $3!="" {print $2, $3; exit}'
}
APPEND_META=$(append_meta "$T" || true)

# Число строк и md5 содержимого (строки упорядочены по тексту — порядок не зависит от физического размещения).
sig() {
  local db=$1 tbl=$2 extra=${3:-}
  ident_ok "$tbl" || { echo "restore-test: недопустимое имя таблицы $tbl" >&2; return 1; }
  "${PSQL[@]}" -d "$db" -tA -c "SELECT count(*) || ' ' || md5(coalesce(string_agg(t::text, E'\n' ORDER BY t::text), '')) FROM public.\"$tbl\" t $extra"
}
copy_max_id() {
  local db=$1 tbl=$2 col=$3
  ident_ok "$tbl" && ident_ok "$col" || return 1
  "${PSQL[@]}" -d "$db" -tA -c "SELECT COALESCE(max(\"$col\"), 0) FROM public.\"$tbl\" -- restore_test_copy_max" | tr -d '[:space:]'
}
live_max_before() {
  local db=$1 tbl=$2 idc=$3 tsc=$4 ts=$5
  ident_ok "$tbl" && ident_ok "$idc" && ident_ok "$tsc" || return 1
  [[ "$ts" =~ ^[0-9]{4}-[0-9]{2}-[0-9]{2}\ [0-9]{2}:[0-9]{2}:[0-9]{2}\+00$ ]] || return 1
  "${PSQL[@]}" -d "$db" -tA -c "SELECT COALESCE(max(\"$idc\"), 0) FROM public.\"$tbl\" t WHERE t.\"$tsc\" < '$ts'::timestamptz -- restore_test_live_max_before" | tr -d '[:space:]'
}

for tbl in "${SRC_TABLES[@]}"; do
  if ! ident_ok "$tbl"; then
    echo "restore-test: недопустимое имя таблицы $tbl" >&2
    fail=1
    continue
  fi
  cols=$(append_cols "$tbl")
  idc=${cols%% *}
  tsc=${cols#* }
  if [ -n "$dump_ts" ] && [ -n "$cols" ] && [ "$idc" != "$cols" ] && ident_ok "$idc" && ident_ok "$tsc"; then
    cmax=$(copy_max_id "$T" "$tbl" "$idc")
    lmax=$(live_max_before "$POSTGRES_DB" "$tbl" "$idc" "$tsc" "$dump_ts")
    [[ "$cmax" =~ ^[0-9]+$ ]] || { echo "restore-test: не удалось прочитать max($idc) копии $tbl" >&2; fail=1; continue; }
    [[ "$lmax" =~ ^[0-9]+$ ]] || { echo "restore-test: не удалось прочитать max($idc) источника $tbl до дампа" >&2; fail=1; continue; }
    src=$(sig "$POSTGRES_DB" "$tbl" "WHERE t.\"$idc\" <= $cmax")
    dst=$(sig "$T" "$tbl" 2>/dev/null || echo "нет")
    if [ "$src" = "$dst" ] && [ "$lmax" -le "$cmax" ]; then
      printf "%-18s источник %-40s копия %-40s %s\n" "$tbl" "$src" "$dst" "OK (срез id<=$cmax, до $dump_ts)"
    else
      why="РАЗЛИЧИЕ"
      if [ "$src" = "$dst" ] && [ "$lmax" -gt "$cmax" ]; then
        why="РАЗЛИЧИЕ (в источнике id $lmax с меткой раньше дампа, в копии max $cmax)"
      fi
      printf "%-18s источник %-40s копия %-40s %s\n" "$tbl" "$src" "$dst" "$why"
      fail=1
    fi
  else
    src=$(sig "$POSTGRES_DB" "$tbl")
    dst=$(sig "$T" "$tbl" 2>/dev/null || echo "нет")
    printf "%-18s источник %-40s копия %-40s %s\n" "$tbl" "$src" "$dst" "$([ "$src" = "$dst" ] && echo OK || echo РАЗЛИЧИЕ)"
    [ "$src" = "$dst" ] || fail=1
  fi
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

# Аватары (ADR 0054, 0076): каждый avatar_key копии — файл <key>.webp, каждая заявка avatar_pending_key — файл
# pending/<key>.webp в архиве рядом с дампом (если каталог был). В копии до миграции 00043 столбца заявок нет — список пуст.
AA="${F%.dump}.avatars.tar.gz"
mapfile -t AKEYS < <("${PSQL[@]}" -d "$T" -tA -c "SELECT avatar_key FROM viewer_users WHERE avatar_key IS NOT NULL ORDER BY 1" 2>/dev/null | grep -v '^$' || true)
mapfile -t APKEYS < <("${PSQL[@]}" -d "$T" -tA -c "SELECT avatar_pending_key FROM viewer_users WHERE avatar_pending_key IS NOT NULL ORDER BY 1" 2>/dev/null | grep -v '^$' || true)
if [ -f "$AA" ]; then
  if ( cd "$(dirname "$AA")" && sha256sum -c "$(basename "$AA").sha256" ) && AFILES=$(tar -tzf "$AA"); then
    miss=0
    for k in "${AKEYS[@]}"; do [ -z "$k" ] && continue; printf '%s\n' "$AFILES" | grep -qxE -- "\./$k\.webp" || { echo "аватар $k нет в архиве"; miss=1; }; done
    for k in "${APKEYS[@]}"; do [ -z "$k" ] && continue; printf '%s\n' "$AFILES" | grep -qxE -- "\./pending/$k\.webp" || { echo "аватар на проверке $k нет в архиве"; miss=1; }; done
    echo "аватары: в БД ${#AKEYS[@]}, на проверке ${#APKEYS[@]}, файлов в архиве $(printf '%s\n' "$AFILES" | grep -cE '\.webp$' || true) $([ $miss = 0 ] && echo OK || echo РАЗЛИЧИЕ)"
    [ $miss = 0 ] || fail=1
  else echo "аватары: архив повреждён ($AA)"; fail=1; fi
elif [ "${#AKEYS[@]}" -gt 0 ] || [ "${#APKEYS[@]}" -gt 0 ]; then
  echo "аватары: в БД ${#AKEYS[@]}, на проверке ${#APKEYS[@]}, архива $AA нет — копия неполная"; fail=1
fi


# Кадры (ADR 0073): каждый key копии — файлы <key>.webp и <key>-thumb.webp в архиве рядом с дампом (если каталог был).
FA="${F%.dump}.frames.tar.gz"
mapfile -t FKEYS < <("${PSQL[@]}" -d "$T" -tA -c "SELECT key FROM anime_frames ORDER BY 1" 2>/dev/null | grep -v '^$' || true)
if [ -f "$FA" ]; then
  if ( cd "$(dirname "$FA")" && sha256sum -c "$(basename "$FA").sha256" ) && FFILES=$(tar -tzf "$FA"); then
    miss=0
    for k in "${FKEYS[@]}"; do
      [ -z "$k" ] && continue
      printf '%s\n' "$FFILES" | grep -qxE -- "\./$k\.webp" || { echo "кадр $k нет в архиве"; miss=1; }
      printf '%s\n' "$FFILES" | grep -qxE -- "\./$k-thumb\.webp" || { echo "кадр $k-thumb нет в архиве"; miss=1; }
    done
    echo "кадры: в БД ${#FKEYS[@]}, файлов в архиве $(printf '%s\n' "$FFILES" | grep -cE '\.webp$' || true) $([ $miss = 0 ] && echo OK || echo РАЗЛИЧИЕ)"
    [ $miss = 0 ] || fail=1
  else echo "кадры: архив повреждён ($FA)"; fail=1; fi
elif [ "${#FKEYS[@]}" -gt 0 ]; then
  echo "кадры: в БД ${#FKEYS[@]}, архива $FA нет — копия неполная"; fail=1
fi

# Видео (ADR 0011/0012): распаковка в новый каталог и проверка ссылок БД → файлы.
MA="${F%.dump}.media.tar"
mapfile -t MKEYS < <("${PSQL[@]}" -d "$T" -tA -c "SELECT 's ' || storage_key FROM media_sources UNION ALL SELECT 'h ' || hls_key FROM media_sources WHERE hls_key IS NOT NULL ORDER BY 1" 2>/dev/null | grep -v '^$' || true)
if [ -f "$MA" ]; then
  if ( cd "$(dirname "$MA")" && sha256sum -c "$(basename "$MA").sha256" ); then
    MEDIA_TMP=$(mktemp -d "$STAGE/goanime-restore-media-XXXXXX")
    tar -xf "$MA" -C "$MEDIA_TMP"
    MS="$(cd "$(dirname "$MA")" && pwd)/$(basename "${F%.dump}").media.sha256sums"
    if ( cd "$MEDIA_TMP" && sha256sum -c --quiet "$MS" ); then
      echo "видео: файлов $(find "$MEDIA_TMP" -type f | wc -l), контрольные суммы OK"
    else echo "видео: контрольные суммы различаются"; fail=1; fi
    miss=0 nsrc=0 nhls=0
    for kv in "${MKEYS[@]}"; do
      k=${kv#? }
      [[ "$k" =~ ^[0-9a-f]{32}$ ]] || { echo "видео: недопустимый ключ $k"; miss=1; continue; }
      case "$kv" in
        s\ *) nsrc=$((nsrc + 1)); [ -f "$MEDIA_TMP/sources/$k" ] || { echo "исходник $k нет в архиве"; miss=1; };;
        h\ *) nhls=$((nhls + 1)); d="$MEDIA_TMP/hls/$k"
          if [ ! -f "$d/master.m3u8" ]; then echo "HLS $k: нет master.m3u8"; miss=1; continue; fi
          while read -r pl; do
            [ -f "$d/$pl" ] || { echo "HLS $k: нет $pl"; miss=1; continue; }
            pd=$(dirname "$pl")
            while read -r ref; do [ -f "$d/$pd/$ref" ] || { echo "HLS $k: нет $pd/$ref"; miss=1; }; done < <(
              { grep -v '^#' "$d/$pl" | grep -v '^$'; grep -o 'URI="[^"]*"' "$d/$pl" | sed 's/^URI="//; s/"$//'; } || true)
          done < <(grep -v '^#' "$d/master.m3u8" | grep -v '^$' || true);;
      esac
    done
    echo "видео: в БД исходников $nsrc, HLS $nhls $([ $miss = 0 ] && echo OK || echo РАЗЛИЧИЕ)"
    [ $miss = 0 ] || fail=1
  else echo "видео: архив повреждён ($MA)"; fail=1; fi
elif [ "${#MKEYS[@]}" -gt 0 ]; then
  echo "видео: в БД ${#MKEYS[@]} ссылок на файлы, архива $MA нет — копия неполная"; fail=1
fi

if [ "${RESTORE_SMOKE:-1}" = 1 ]; then
  # Smoke: приложение на копии (свободный порт из 18081–18999 — параллельные запуски не делят порт),
  # /readyz и каталог. Без go — готовый bin/web (сервер).
  # APP_METRICS_ADDR пустой: иначе второй процесс наследует 127.0.0.1:9101 из .env и
  # не стартует на живом сервере (порт уже слушает goanime.service). Других слушателей
  # у bin/web нет (только APP_ADDR и метрики).
  # Почта выключена (APP_MAIL пустой — loadMail сразу выходит). Иначе с живого .env
  # приходит APP_SMTP_USER без APP_SMTP_PASSWORD (пароль в /root/goanime-smtp.env у
  # goanime.service), и конфиг падает: «задаются вместе». Писем smoke не шлёт.
  PORT=""
  for _ in $(seq 1 50); do
    p=$(( 18081 + RANDOM % 919 ))
    if ! (exec 3<>"/dev/tcp/127.0.0.1/$p") 2>/dev/null; then PORT=$p; break; fi
  done
  [ -n "$PORT" ] || { echo "restore-test: нет свободного порта для smoke" >&2; exit 1; }
  RESTORE_URL="postgres://$POSTGRES_USER:$POSTGRES_PASSWORD@127.0.0.1:${POSTGRES_PORT:-5433}/$T?sslmode=disable"
  if command -v go >/dev/null 2>&1; then
    WEB_TMP=$(mktemp "$STAGE/goanime-web-restore-XXXXXX"); go build -o "$WEB_TMP" ./cmd/web; WEB=$WEB_TMP
  else WEB=./bin/web; fi
  WEB_LOG="$STAGE/goanime-restore-$T.log"
  # Если ключа барьера нет в окружении (файл не подключён в тесте) — одноразовый для этого smoke, не печатаем.
  if [ -z "${APP_AGE_KEY:-}" ]; then
    APP_AGE_KEY=$(openssl rand -base64 32)
    export APP_AGE_KEY
  fi
  APP_ENV=dev APP_ADDR=127.0.0.1:$PORT APP_DATABASE_URL="$RESTORE_URL" APP_METRICS_ADDR='' APP_MAIL='' APP_MAIL_FROM='' APP_MAIL_OUTBOX='' APP_SMTP_ADDR='' APP_SMTP_USER='' APP_SMTP_PASSWORD='' "$WEB" >"$WEB_LOG" 2>&1 &
  pid=$!
  for _ in $(seq 1 50); do curl -fs "http://127.0.0.1:$PORT/livez" >/dev/null && break; sleep 0.2; done
  # Порт мог занять параллельный запуск: отвечать должен наш процесс.
  kill -0 "$pid" 2>/dev/null || { echo "restore-test: smoke-процесс завершился (см. $WEB_LOG)" >&2; fail=1; }
  r=$(curl -s -o /dev/null -w '%{http_code}' "http://127.0.0.1:$PORT/readyz" || true)
  # Пустой каталог (контент не загружен / публикация выключена): шаблон пишет «Ничего не найдено.», без «Найдено: N».
  # Подтверждение возраста — через POST /age (подписанная cookie; старое v1 не принимается).
  # shellcheck source=lib-age-confirm.sh disable=SC1091
  . "$SCRIPT_DIR/lib-age-confirm.sh"
  AGE_JAR="$STAGE/goanime-restore-age-$$.jar"
  body=""
  if age_confirm "http://127.0.0.1:$PORT" "$AGE_JAR"; then
    body=$(curl -s -b "$AGE_JAR" "http://127.0.0.1:$PORT/catalog" || true)
  fi
  rm -f "$AGE_JAR"
  c=$(printf '%s\n' "$body" | grep -o 'Найдено: [0-9]*' | head -1 || true)
  if [ -z "$c" ] && printf '%s\n' "$body" | grep -q 'Ничего не найдено.'; then
    c='Ничего не найдено.'
  fi
  echo "smoke: /readyz $r, каталог «$c»"
  [ "$r" = 200 ] && [ -n "$c" ] || fail=1
fi
echo "длительность: $(( $(date +%s) - start )) с"
[ $fail -eq 0 ] && echo "restore-test: OK" || { echo "restore-test: ОШИБКА"; exit 1; }
