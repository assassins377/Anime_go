#!/usr/bin/env bash
# Плановый запуск restore-test (ADR 0078): свежий локальный дамп, метрики textfile, без живой БД и портов.
# Использование: scripts/run-restore-test.sh [каталог копий]   (по умолчанию /opt/anime_go/backups)
# Не создаёт новую копию: без аргумента restore-test.sh снял бы свежий дамп. Здесь всегда
# проверяется самый новый goanime-*.dump в каталоге. Временные файлы — RESTORE_TMPDIR, иначе
# BACKUP_TMPDIR, иначе <каталог>/.tmp (на srv177 /opt/anime_go/backups/.tmp, не /tmp).
# Недостаточно свободного места — пропуск (код 2), метрика last_skip (не last_failure), диск не заполняем (ADR 0082).
# Параллельно с goanime-backup.service не идёт: ожидание unit и общий flock
# ($BACKUP_LOCK_FILE, иначе <tmpdir>/goanime-job.lock). Живую БД скрипт restore-test.sh
# не меняет (только читает схему для сверки, пишет во временную БД). Smoke — с выключенной почтой.
set -euo pipefail
umask 077
cd "$(dirname "$0")/.."

BACKUPS=${1:-/opt/anime_go/backups}
STATUS=${RESTORE_TEST_STATUS_FILE:-/var/lib/goanime/restore-test.prom}
TEXTFILE_DIR=${RESTORE_TEST_TEXTFILE_DIR:-}
RESTORE_TMPDIR=${RESTORE_TMPDIR:-${BACKUP_TMPDIR:-$BACKUPS/.tmp}}
BACKUP_TMPDIR=${BACKUP_TMPDIR:-$RESTORE_TMPDIR}
LOCK=${BACKUP_LOCK_FILE:-$RESTORE_TMPDIR/goanime-job.lock}
LOCK_TIMEOUT=${RESTORE_TEST_LOCK_TIMEOUT:-3600}
# Запас сверх распаковки архивов и временной БД: 512 МиБ.
MARGIN=${RESTORE_TEST_DISK_MARGIN:-536870912}
WROTE=0
DURATION=0
DUMP_AGE=0
START=$(date +%s)

# read_metric <имя> — прежнее значение из файла состояния (0, если нет).
read_metric() {
  local v=0
  if [ -f "$STATUS" ]; then
    v=$(awk -v n="$1" '$1==n{print $2}' "$STATUS" 2>/dev/null || true)
  fi
  printf '%s' "${v:-0}"
}

# write_status <успех> <провал> <длительность> <возраст дампа> [пропуск]
# Пустой аргумент — сохранить прежнее значение.
write_status() {
  local ok fail dur age skip
  ok=$(read_metric goanime_restore_test_last_success_timestamp_seconds)
  fail=$(read_metric goanime_restore_test_last_failure_timestamp_seconds)
  dur=$(read_metric goanime_restore_test_last_duration_seconds)
  age=$(read_metric goanime_restore_test_dump_age_seconds)
  skip=$(read_metric goanime_restore_test_last_skip_timestamp_seconds)
  ok=${1:-$ok}; fail=${2:-$fail}; dur=${3:-$dur}; age=${4:-$age}; skip=${5:-$skip}
  ok=${ok:-0}; fail=${fail:-0}; dur=${dur:-0}; age=${age:-0}; skip=${skip:-0}
  mkdir -p "$(dirname "$STATUS")"
  {
    echo "# HELP goanime_restore_test_last_success_timestamp_seconds Время последней успешной проверки restore-test (unix)."
    echo "# TYPE goanime_restore_test_last_success_timestamp_seconds gauge"
    echo "goanime_restore_test_last_success_timestamp_seconds $ok"
    echo "# HELP goanime_restore_test_last_failure_timestamp_seconds Время последнего провала scripts/run-restore-test.sh (unix)."
    echo "# TYPE goanime_restore_test_last_failure_timestamp_seconds gauge"
    echo "goanime_restore_test_last_failure_timestamp_seconds $fail"
    echo "# HELP goanime_restore_test_last_duration_seconds Длительность последней (успешной или проваленной) проверки, секунды."
    echo "# TYPE goanime_restore_test_last_duration_seconds gauge"
    echo "goanime_restore_test_last_duration_seconds $dur"
    echo "# HELP goanime_restore_test_dump_age_seconds Возраст проверенного дампа на момент проверки, секунды."
    echo "# TYPE goanime_restore_test_dump_age_seconds gauge"
    echo "goanime_restore_test_dump_age_seconds $age"
    echo "# HELP goanime_restore_test_last_skip_timestamp_seconds Время последнего пропуска restore-test из-за нехватки места (unix)."
    echo "# TYPE goanime_restore_test_last_skip_timestamp_seconds gauge"
    echo "goanime_restore_test_last_skip_timestamp_seconds $skip"
  } > "$STATUS.part"
  chmod 644 "$STATUS.part"
  mv -f "$STATUS.part" "$STATUS"
  if [ -n "$TEXTFILE_DIR" ] && [ -d "$TEXTFILE_DIR" ]; then
    cp -f "$STATUS" "$TEXTFILE_DIR/goanime_restore_test.prom"
    chmod 644 "$TEXTFILE_DIR/goanime_restore_test.prom"
  fi
  WROTE=1
}

fail_now() {
  echo "$1" >&2
  DURATION=$(( $(date +%s) - START ))
  write_status "" "$(date +%s)" "$DURATION" "$DUMP_AGE" || true
  exit 1
}

# Пропуск из-за места: не провал проверки (ADR 0082). Код 2, last_failure не обновляется.
skip_now() {
  echo "$1" >&2
  DURATION=$(( $(date +%s) - START ))
  write_status "" "" "$DURATION" "$DUMP_AGE" "$(date +%s)" || true
  exit 2
}

on_exit() {
  local rc=$?
  [ "$WROTE" = 1 ] && return 0
  if [ "$rc" -ne 0 ]; then
    DURATION=$(( $(date +%s) - START ))
    write_status "" "$(date +%s)" "$DURATION" "$DUMP_AGE" || true
  fi
}
trap on_exit EXIT

mkdir -p "$RESTORE_TMPDIR"
chmod 700 "$RESTORE_TMPDIR"
RESTORE_TMPDIR=$(cd "$RESTORE_TMPDIR" && pwd)
BACKUP_TMPDIR=$RESTORE_TMPDIR

# Возраст/метка дампа: время из имени goanime-<UTC>Z, иначе mtime.
dump_unix() {
  local base
  base=$(basename "$1" .dump)
  if [[ "$base" =~ goanime-([0-9]{4})([0-9]{2})([0-9]{2})T([0-9]{2})([0-9]{2})([0-9]{2})Z$ ]]; then
    date -u -d "${BASH_REMATCH[1]}-${BASH_REMATCH[2]}-${BASH_REMATCH[3]} ${BASH_REMATCH[4]}:${BASH_REMATCH[5]}:${BASH_REMATCH[6]} UTC" +%s
    return 0
  fi
  stat -c %Y "$1"
}

# Самый новый локальный дамп (по метке в имени, иначе mtime).
newest=""
newest_ts=0
shopt -s nullglob
for f in "$BACKUPS"/goanime-*.dump; do
  ts=$(dump_unix "$f")
  if [ -z "$newest" ] || [ "$ts" -gt "$newest_ts" ]; then
    newest=$f
    newest_ts=$ts
  fi
done
shopt -u nullglob
[ -n "$newest" ] || fail_now "restore-test: в $BACKUPS нет goanime-*.dump"

DUMP_TS=$newest_ts
DUMP_AGE=$(( START - DUMP_TS ))
if [ "$DUMP_AGE" -lt 0 ]; then DUMP_AGE=0; fi

# Оценка места: распаковка media.tar (уже без gzip) + сжатые архивы ×3 + запас на временную БД + margin.
file_size() { if [ -f "$1" ]; then stat -c %s "$1"; else echo 0; fi; }
base=${newest%.dump}
dump_sz=$(file_size "$newest")
media_sz=$(file_size "$base.media.tar")
posters_sz=$(file_size "$base.posters.tar.gz")
avatars_sz=$(file_size "$base.avatars.tar.gz")
frames_sz=$(file_size "$base.frames.tar.gz")
# Временная БД в томе Docker: дамп custom-формата небольшой, берём max(64 МиБ, 20×дамп).
db_need=$dump_sz
db_need=$(( db_need * 20 ))
if [ "$db_need" -lt 67108864 ]; then db_need=67108864; fi
need=$(( media_sz + posters_sz * 3 + avatars_sz * 3 + frames_sz * 3 + db_need + MARGIN ))
if [ -n "${RESTORE_TEST_DISK_NEED:-}" ]; then need=$RESTORE_TEST_DISK_NEED; fi

# Свободно на ФС временного каталога; если есть /var/lib/docker — берём минимум (том Postgres).
# Без -P: у GNU df -P и --output вместе дают пустой вывод.
fs_avail() {
  df -B1 --output=avail -- "$1" 2>/dev/null | awk 'NR==2{gsub(/ /,""); print; found=1} END{exit !found}'
}
if [ -n "${RESTORE_TEST_DISK_AVAIL:-}" ]; then
  avail=$RESTORE_TEST_DISK_AVAIL
else
  avail=$(fs_avail "$RESTORE_TMPDIR") || avail=""
  if [ -d /var/lib/docker ]; then
    docker_avail=$(fs_avail /var/lib/docker) || docker_avail=""
    if [ -n "$docker_avail" ] && [ -n "$avail" ] && [ "$docker_avail" -lt "$avail" ]; then
      avail=$docker_avail
    fi
  fi
fi
[ -n "$avail" ] && [ "$avail" -ge 0 ] 2>/dev/null || fail_now "restore-test: не удалось узнать свободное место"
if [ "$avail" -lt "$need" ]; then
  skip_now "restore-test: мало места (свободно $avail байт, нужно $need) — пропуск, диск не заполняем"
fi

# Не пересекаться с идущим бэкапом (таймер уже сдвинут, это страховка).
if command -v systemctl >/dev/null 2>&1; then
  waited=0
  while systemctl is-active --quiet goanime-backup.service 2>/dev/null; do
    if [ "$waited" -ge "$LOCK_TIMEOUT" ]; then
      fail_now "restore-test: goanime-backup.service не завершился за ${LOCK_TIMEOUT}с"
    fi
    sleep 5
    waited=$((waited + 5))
  done
fi

mkdir -p "$(dirname "$LOCK")"
exec 9>"$LOCK"
if ! flock -w "$LOCK_TIMEOUT" 9; then
  fail_now "restore-test: не удалось взять блокировку $LOCK за ${LOCK_TIMEOUT}с (идёт бэкап?)"
fi

echo "restore-test: проверяем $newest (возраст ${DUMP_AGE}с)"
# Почту smoke выключает сам restore-test.sh; сюда smtp.env не передаём.
RESTORE_TMPDIR="$RESTORE_TMPDIR" BACKUP_TMPDIR="$BACKUP_TMPDIR" scripts/restore-test.sh "$newest"
DURATION=$(( $(date +%s) - START ))
write_status "$(date +%s)" "" "$DURATION" "$DUMP_AGE"
echo "restore-test: OK за ${DURATION}с, состояние $STATUS"
