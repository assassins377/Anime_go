#!/usr/bin/env bash
# Резервная копия БД: pg_dump -Fc из контейнера docker compose → backups/goanime-<UTC>.dump + .sha256,
# и загруженных постеров (ADR 0008): каталог POSTER_DIR (по умолчанию APP_POSTER_UPLOAD_DIR или media/uploads/posters,
# если есть) → backups/goanime-<UTC>.posters.tar.gz + .sha256 (без недописанных .tmp-*);
# и аватаров зрителей (ADR 0054): AVATAR_DIR (по умолчанию APP_AVATAR_UPLOAD_DIR или media/uploads/avatars,
# если есть) → backups/goanime-<UTC>.avatars.tar.gz + .sha256;
# и кадров тайтла (ADR 0073): FRAME_DIR (по умолчанию APP_FRAME_UPLOAD_DIR или media/uploads/frames,
# если есть) → backups/goanime-<UTC>.frames.tar.gz + .sha256 (без недописанных .tmp-*);
# и видео (ADR 0011/0012): MEDIA_DIR (по умолчанию APP_MEDIA_DIR) — каталоги hls/ и sources/ →
# backups/goanime-<UTC>.media.tar + .sha256 и опись goanime-<UTC>.media.sha256sums (sha256 каждого файла).
# Видео уже сжато — tar без gzip. BACKUP_MEDIA_SOURCES=0 — без исходников (только HLS).
# Порядок: сначала БД, затем файлы — HLS, появившийся после дампа, в копии лишний, но не мешает;
# проверка ссылок БД → файлы — в scripts/restore-test.sh.
# Off-site (ADR 0028, дополнение): при BACKUP_OFFSITE=1 после успешной локальной копии файлы шифруются
# age (открытый ключ BACKUP_AGE_RECIPIENT) и загружаются в S3 (rclone, env_auth). Секретный ключ age
# на сервере не хранится. Провал выгрузки не удаляет локальные копии, пишет offsite-провал и завершает с кодом ≠ 0.
# Использование: scripts/backup.sh [каталог]   (по умолчанию backups/, в .gitignore)
# Ротация: хранится BACKUP_KEEP последних локальных копий (по умолчанию 3, ADR 0082); 0 — не удалять.
# Off-site хранение: BACKUP_OFFSITE_KEEP_DAYS (по умолчанию 30), prune префиксов goanime/<UTC>/.
# Режим «только дозапись» (ADR 0089): BACKUP_OFFSITE_APPEND_ONLY=1 — ключ S3 на сервере без прав на удаление и
# чтение объектов (только List + Put). Скрипт тогда не делает prune и не скачивает копию: загрузка с
# --s3-no-head, сверка по списку (имена, md5 из ETag), срок хранения задаёт lifecycle бакета
# (BACKUP_OFFSITE_KEEP_DAYS в этом режиме только документирует его). По умолчанию 0 — прежнее поведение.
# Порог одиночного PUT в S3: BACKUP_S3_UPLOAD_CUTOFF (по умолчанию 1G, максимум спецификации S3 — 5 GiB),
# чтобы media.tar.age (~275–340 МиБ) не уходил в multipart rclone (дефолт cutoff 200Mi).
# Состояние для метрик (L3 O4, ADR 0028): BACKUP_STATUS_FILE (по умолчанию APP_BACKUP_STATUS_FILE из .env,
# иначе <каталог>/goanime_backup.prom) — textfile Prometheus: время последнего успеха и провала, размер копии,
# и те же числа для off-site. Пишется атомарно (0644): успех — в конце, провал — при любом ненулевом выходе
# (время успеха сохраняется).
# Временные каталоги шифрования и сверки off-site: BACKUP_TMPDIR (по умолчанию <каталог>/.tmp, права 0700),
# не /tmp — на srv177 /tmp это tmpfs ~445 МБ, а media.tar уже больше. Ротация и размер копии смотрят
# только файлы goanime-* в самом каталоге копий и игнорируют .tmp*.
# Общая блокировка с плановым restore-test (ADR 0078): BACKUP_LOCK_FILE, иначе
# <BACKUP_TMPDIR>/goanime-job.lock; ожидание BACKUP_LOCK_TIMEOUT (по умолчанию 3600 с).
set -euo pipefail
umask 077
cd "$(dirname "$0")/.."
set -a; [ -f .env ] && . ./.env; set +a
# Несекретные настройки off-site (бакет, endpoint). Секрет S3 — отдельный файл, mode 600.
# BACKUP_OFFSITE_ENV позволяет тестам не подхватывать серверный /etc/goanime/backup-offsite.env.
BACKUP_OFFSITE_ENV=${BACKUP_OFFSITE_ENV:-/etc/goanime/backup-offsite.env}
if [ -f "$BACKUP_OFFSITE_ENV" ]; then set -a; # shellcheck source=/dev/null
  . "$BACKUP_OFFSITE_ENV"; set +a; fi
OUT=${1:-backups}
mkdir -p "$OUT"
STATUS=${BACKUP_STATUS_FILE:-${APP_BACKUP_STATUS_FILE:-$OUT/goanime_backup.prom}}
TEXTFILE_DIR=${BACKUP_TEXTFILE_DIR:-}
# Крупные временные файлы off-site — на диск, рядом с копиями (или BACKUP_TMPDIR).
BACKUP_TMPDIR=${BACKUP_TMPDIR:-$OUT/.tmp}
STAGING_DIRS=()

# read_metric <имя> — прежнее значение из файла состояния (0, если нет).
read_metric() {
  local v=0
  if [ -f "$STATUS" ]; then
    v=$(awk -v n="$1" '$1==n{print $2}' "$STATUS" 2>/dev/null || true)
  fi
  printf '%s' "${v:-0}"
}

# write_status <лок.успех> <лок.провал> <лок.размер> <off.успех> <off.провал> <off.размер> <off.префиксов> <off.старейший>
# Пустой аргумент — сохранить прежнее значение.
write_status() {
  local ok fail size ook ofail osize opfx ooldest
  ok=$(read_metric goanime_backup_last_success_timestamp_seconds)
  fail=$(read_metric goanime_backup_last_failure_timestamp_seconds)
  size=$(read_metric goanime_backup_last_size_bytes)
  ook=$(read_metric goanime_backup_offsite_last_success_timestamp_seconds)
  ofail=$(read_metric goanime_backup_offsite_last_failure_timestamp_seconds)
  osize=$(read_metric goanime_backup_offsite_last_size_bytes)
  opfx=$(read_metric goanime_backup_offsite_prefixes)
  ooldest=$(read_metric goanime_backup_offsite_oldest_timestamp_seconds)
  ok=${1:-$ok}; fail=${2:-$fail}; size=${3:-$size}
  ook=${4:-$ook}; ofail=${5:-$ofail}; osize=${6:-$osize}
  opfx=${7:-$opfx}; ooldest=${8:-$ooldest}
  ok=${ok:-0}; fail=${fail:-0}; size=${size:-0}
  ook=${ook:-0}; ofail=${ofail:-0}; osize=${osize:-0}
  opfx=${opfx:-0}; ooldest=${ooldest:-0}
  mkdir -p "$(dirname "$STATUS")"
  {
    echo "# HELP goanime_backup_last_success_timestamp_seconds Время последней успешной локальной резервной копии (unix)."
    echo "# TYPE goanime_backup_last_success_timestamp_seconds gauge"
    echo "goanime_backup_last_success_timestamp_seconds $ok"
    echo "# HELP goanime_backup_last_failure_timestamp_seconds Время последнего провала локальной копии scripts/backup.sh (unix)."
    echo "# TYPE goanime_backup_last_failure_timestamp_seconds gauge"
    echo "goanime_backup_last_failure_timestamp_seconds $fail"
    echo "# HELP goanime_backup_last_size_bytes Размер последней успешной локальной копии, байт."
    echo "# TYPE goanime_backup_last_size_bytes gauge"
    echo "goanime_backup_last_size_bytes $size"
    echo "# HELP goanime_backup_offsite_last_success_timestamp_seconds Время последней успешной выгрузки off-site (unix)."
    echo "# TYPE goanime_backup_offsite_last_success_timestamp_seconds gauge"
    echo "goanime_backup_offsite_last_success_timestamp_seconds $ook"
    echo "# HELP goanime_backup_offsite_last_failure_timestamp_seconds Время последнего провала выгрузки off-site (unix)."
    echo "# TYPE goanime_backup_offsite_last_failure_timestamp_seconds gauge"
    echo "goanime_backup_offsite_last_failure_timestamp_seconds $ofail"
    echo "# HELP goanime_backup_offsite_last_size_bytes Размер последней успешной off-site копии (шифротекст), байт."
    echo "# TYPE goanime_backup_offsite_last_size_bytes gauge"
    echo "goanime_backup_offsite_last_size_bytes $osize"
    echo "# HELP goanime_backup_offsite_prefixes Число префиксов goanime/<UTC>/ в S3 (режим только дозапись; 0 — не измерялось)."
    echo "# TYPE goanime_backup_offsite_prefixes gauge"
    echo "goanime_backup_offsite_prefixes $opfx"
    echo "# HELP goanime_backup_offsite_oldest_timestamp_seconds Время самого старого префикса в S3 (unix; 0 — не измерялось)."
    echo "# TYPE goanime_backup_offsite_oldest_timestamp_seconds gauge"
    echo "goanime_backup_offsite_oldest_timestamp_seconds $ooldest"
  } > "$STATUS.part"
  chmod 644 "$STATUS.part"
  mv -f "$STATUS.part" "$STATUS"
  if [ -n "$TEXTFILE_DIR" ] && [ -d "$TEXTFILE_DIR" ]; then
    cp -f "$STATUS" "$TEXTFILE_DIR/goanime_backup.prom"
    chmod 644 "$TEXTFILE_DIR/goanime_backup.prom"
  fi
}

LOCAL_OK=0

# prepare_backup_tmpdir — каталог 0700 на диске (по умолчанию <каталог копий>/.tmp, не /tmp).
prepare_backup_tmpdir() {
  mkdir -p "$BACKUP_TMPDIR"
  chmod 700 "$BACKUP_TMPDIR"
  BACKUP_TMPDIR=$(cd "$BACKUP_TMPDIR" && pwd)
}

cleanup_staging() {
  local d
  if [ "${#STAGING_DIRS[@]}" -gt 0 ]; then
    for d in "${STAGING_DIRS[@]}"; do
      rm -rf -- "$d"
    done
  fi
  STAGING_DIRS=()
}

on_exit() {
  local rc=$?
  cleanup_staging
  if [ "$rc" -ne 0 ]; then
    if [ "$LOCAL_OK" = 1 ]; then
      write_status "" "" "" "" "$(date +%s)" "" || true
      echo "бэкап: локальная копия есть, выгрузка off-site ПРОВАЛЕНА (код $rc): $STATUS" >&2
    else
      write_status "" "$(date +%s)" "" || true
      echo "бэкап ПРОВАЛЕН (код $rc): $STATUS" >&2
    fi
  fi
}
trap on_exit EXIT

# Каталог 0700 и общая блокировка с run-restore-test.sh (общий .tmp, нагрузка на Postgres).
prepare_backup_tmpdir
_lock=${BACKUP_LOCK_FILE:-$BACKUP_TMPDIR/goanime-job.lock}
_timeout=${BACKUP_LOCK_TIMEOUT:-3600}
exec 9>"$_lock"
if ! flock -w "$_timeout" 9; then
  echo "бэкап: не удалось взять блокировку $_lock за ${_timeout}с (идёт restore-test?)" >&2
  exit 1
fi

# Место на диске (ADR 0082), до записи файлов копии.
# size = max(размер последней локальной копии goanime-<UTC>.* в корне каталога,
#            сумма живых каталогов media/posters/avatars/frames; 0, если нет ни того ни другого)
# need = 3 * size + BACKUP_DISK_MARGIN
# BACKUP_DISK_MARGIN по умолчанию 536870912 (512 МиБ).
# 3× — новая локальная копия + шифротекст off-site + повторная скачка для сверки (ADR 0028).
# Формула одна и при BACKUP_OFFSITE=0 (консервативно). Ротация старых копий ещё не выполнена:
# already-on-disk слоты в need не входят.
# avail — минимум свободного на ФС каталога копий и BACKUP_TMPDIR (df, байты, без -P).
# BACKUP_DISK_NEED / BACKUP_DISK_AVAIL — подмена для тестов.
# Если avail < need — выход ≠ 0, метрика провала (trap), файлы новой копии не пишутся.
backup_fs_avail() {
  df -B1 --output=avail -- "$1" 2>/dev/null | awk 'NR==2{gsub(/ /,""); print; found=1} END{exit !found}'
}
backup_last_size() {
  local newest base
  newest=$(ls -1t "$OUT"/goanime-*.dump 2>/dev/null | head -n 1 || true)
  [ -n "$newest" ] || { echo 0; return; }
  base=$(basename "$newest" .dump)
  find "$OUT" -maxdepth 1 -type f -name "$base.*" -printf '%s\n' | awk '{t+=$1} END {print t+0}'
}
backup_live_estimate() {
  local s=0 d bytes
  for d in \
    "${MEDIA_DIR:-${APP_MEDIA_DIR:-}}" \
    "${POSTER_DIR:-${APP_POSTER_UPLOAD_DIR:-media/uploads/posters}}" \
    "${AVATAR_DIR:-${APP_AVATAR_UPLOAD_DIR:-media/uploads/avatars}}" \
    "${FRAME_DIR:-${APP_FRAME_UPLOAD_DIR:-media/uploads/frames}}"; do
    [ -n "$d" ] && [ -d "$d" ] || continue
    bytes=$(du -sb "$d" 2>/dev/null | awk '{print $1+0}')
    s=$((s + ${bytes:-0}))
  done
  echo "$s"
}

MARGIN=${BACKUP_DISK_MARGIN:-536870912}
case "$MARGIN" in ''|*[!0-9]*) echo "BACKUP_DISK_MARGIN должен быть числом" >&2; exit 1;; esac
_last=$(backup_last_size)
_est=$(backup_live_estimate)
_size=$_last
[ "$_est" -gt "$_size" ] && _size=$_est
if [ -n "${BACKUP_DISK_NEED:-}" ]; then
  _need=$BACKUP_DISK_NEED
else
  _need=$((3 * _size + MARGIN))
fi
case "$_need" in ''|*[!0-9]*) echo "BACKUP_DISK_NEED должен быть числом" >&2; exit 1;; esac
if [ -n "${BACKUP_DISK_AVAIL:-}" ]; then
  _avail=$BACKUP_DISK_AVAIL
else
  _out_abs=$(cd "$OUT" && pwd)
  _avail=$(backup_fs_avail "$_out_abs") || _avail=""
  _tmp_avail=$(backup_fs_avail "$BACKUP_TMPDIR") || _tmp_avail=""
  if [ -n "$_tmp_avail" ] && [ -n "$_avail" ] && [ "$_tmp_avail" -lt "$_avail" ]; then
    _avail=$_tmp_avail
  fi
fi
case "$_avail" in ''|*[!0-9]*) echo "бэкап: не удалось узнать свободное место" >&2; exit 1;; esac
if [ "$_avail" -lt "$_need" ]; then
  echo "бэкап: мало места (свободно $_avail байт, нужно $_need байт; формула 3×${_size} + запас ${MARGIN}) — прерван, диск не заполняем" >&2
  exit 1
fi

# offsite_upload <каталог> <метка UTC> — шифрует, загружает, сверяет, ротация 30 дней.
# Секрет AWS не печатает. Локальные файлы не удаляет.
offsite_upload() {
  local dir=$1 ts=$2
  local recip=${BACKUP_AGE_RECIPIENT:-/etc/goanime/backup-age.pub}
  local s3env=${BACKUP_S3_ENV:-/root/goanime-s3.env}
  local conf=${RCLONE_CONFIG:-/etc/goanime/rclone.conf}
  local bucket=${BACKUP_OFFSITE_BUCKET:-}
  local prefix=${BACKUP_OFFSITE_PREFIX:-goanime}
  local keep=${BACKUP_OFFSITE_KEEP_DAYS:-30}
  local append=${BACKUP_OFFSITE_APPEND_ONLY:-0}
  local remote="twc:${bucket}/${prefix}/${ts}"
  case "$keep" in ''|*[!0-9]*) echo "BACKUP_OFFSITE_KEEP_DAYS должен быть числом" >&2; return 1;; esac
  case "$append" in 0|1) ;; *) echo "BACKUP_OFFSITE_APPEND_ONLY должен быть 0 или 1" >&2; return 1;; esac
  # Режим дозаписи: ключ без GetObject, поэтому rclone не должен делать HEAD после загрузки.
  local up_extra=()
  if [ "$append" = 1 ]; then up_extra=(--s3-no-head); fi
  [ -n "$bucket" ] || { echo "off-site: не задан BACKUP_OFFSITE_BUCKET" >&2; return 1; }
  [ -f "$recip" ] || { echo "off-site: нет открытого ключа age ($recip)" >&2; return 1; }
  [ -f "$s3env" ] || { echo "off-site: нет файла реквизитов S3" >&2; return 1; }
  [ -f "$conf" ] || { echo "off-site: нет $conf" >&2; return 1; }
  command -v age >/dev/null || { echo "off-site: нет age" >&2; return 1; }
  command -v rclone >/dev/null || { echo "off-site: нет rclone" >&2; return 1; }
  set -a
  # shellcheck source=/dev/null
  . "$s3env"
  set +a
  [ -n "${AWS_ACCESS_KEY_ID:-}" ] && [ -n "${AWS_SECRET_ACCESS_KEY:-}" ] || { echo "off-site: пустые реквизиты S3" >&2; return 1; }

  prepare_backup_tmpdir || return 1

  local tmp chk
  tmp=$(mktemp -d "$BACKUP_TMPDIR/goanime-offsite-XXXXXX")
  STAGING_DIRS+=("$tmp")

  local src name
  : > "$tmp/manifest.sha256"
  for src in "$dir/goanime-$ts.dump" "$dir/goanime-$ts.dump.sha256" \
             "$dir/goanime-$ts.posters.tar.gz" "$dir/goanime-$ts.posters.tar.gz.sha256" \
             "$dir/goanime-$ts.avatars.tar.gz" "$dir/goanime-$ts.avatars.tar.gz.sha256" \
             "$dir/goanime-$ts.frames.tar.gz" "$dir/goanime-$ts.frames.tar.gz.sha256" \
             "$dir/goanime-$ts.media.tar" "$dir/goanime-$ts.media.tar.sha256" \
             "$dir/goanime-$ts.media.sha256sums"; do
    [ -f "$src" ] || continue
    name=$(basename "$src")
    ( cd "$dir" && sha256sum "$name" ) >> "$tmp/manifest.sha256"
    age -R "$recip" -o "$tmp/${name}.age" "$src"
  done
  [ -s "$tmp/manifest.sha256" ] || { echo "off-site: нечего шифровать" >&2; return 1; }
  age -R "$recip" -o "$tmp/goanime-$ts.manifest.sha256.age" "$tmp/manifest.sha256"
  ( cd "$tmp" && sha256sum -- *.age ) > "$tmp/ciphertext.sha256"

  rclone copy "$tmp" "$remote" --config "$conf" --s3-acl private --retries 3 --low-level-retries 5 \
    --s3-upload-cutoff "${BACKUP_S3_UPLOAD_CUTOFF:-1G}" \
    ${up_extra[@]+"${up_extra[@]}"} \
    --include '*.age' --include 'ciphertext.sha256' --checksum
  if [ "$append" = 1 ]; then
    # Сверка по списку объектов (нужен только s3:ListBucket): те же имена и md5 из ETag (одиночный PUT —
    # настоящий md5 тела). Отличие, лишний или недостающий файл — провал.
    local want got
    want=$( cd "$tmp" && md5sum -- *.age ciphertext.sha256 | LC_ALL=C sort -k2 )
    got=$(rclone md5sum "$remote" --config "$conf" --retries 3 | LC_ALL=C sort -k2)
    [ "$want" = "$got" ] || { echo "off-site: сверка по списку (имена, md5) не совпала" >&2; return 1; }
  else
    # Сверка: размер и контрольная сумма шифротекста (скачивание во временный каталог на диске).
    chk=$(mktemp -d "$BACKUP_TMPDIR/goanime-offsite-check-XXXXXX")
    STAGING_DIRS+=("$chk")
    rclone copy "$remote" "$chk" --config "$conf" --retries 3
    ( cd "$chk" && sha256sum -c "$tmp/ciphertext.sha256" ) || { echo "off-site: сверка загрузки не совпала" >&2; return 1; }
  fi

  local osz
  osz=$(find "$tmp" -maxdepth 1 -type f \( -name '*.age' -o -name 'ciphertext.sha256' \) -printf '%s\n' | awk '{s+=$1} END {print s+0}')
  echo "off-site: $remote (шифротекст ${osz} байт)"

  # Ротация: префиксы старше KEEP дней (имя = UTC метка). Только что загруженный не трогаем.
  # В режиме дозаписи удаляет lifecycle бакета (ADR 0089); скрипт только меряет префиксы для метрик.
  if [ "$append" = 1 ]; then
    local lst first
    lst=$(rclone lsf --dirs-only --config "$conf" "twc:${bucket}/${prefix}/" 2>/dev/null | LC_ALL=C sort || true)
    OFFSITE_PREFIXES=$(printf '%s\n' "$lst" | grep -cE '^[0-9]{8}T[0-9]{6}Z/?$' || true)
    first=$(printf '%s\n' "$lst" | grep -E '^[0-9]{8}T[0-9]{6}Z/?$' | head -n 1 || true)
    if [ -n "$first" ]; then
      first=${first%/}
      OFFSITE_OLDEST=$(date -u -d "${first:0:4}-${first:4:2}-${first:6:2} ${first:9:2}:${first:11:2}:${first:13:2}" +%s 2>/dev/null || true)
    fi
    echo "off-site: режим только дозапись, ротация — lifecycle бакета (префиксов: ${OFFSITE_PREFIXES:-?})"
  elif [ "$keep" -gt 0 ]; then
    local cut names p d
    cut=$(date -u -d "@$(( $(date -u +%s) - keep*86400 ))" +%Y%m%dT%H%M%SZ)
    names=$(rclone lsf --dirs-only --config "$conf" "twc:${bucket}/${prefix}/" || true)
    while IFS= read -r p; do
      p=${p%/}
      d=${p##*/}
      [[ "$d" =~ ^[0-9]{8}T[0-9]{6}Z$ ]] || continue
      [ "$d" != "$ts" ] || continue
      if [[ "$d" < "$cut" ]]; then
        rclone purge --config "$conf" "twc:${bucket}/${prefix}/${d}" && echo "off-site ротация: удалён ${prefix}/${d}"
      fi
    done <<< "$names"
  fi
  # вернуть размер через глобальную, чтобы write_status снаружи знал
  OFFSITE_SIZE=$osz
  cleanup_staging
}

TS=$(date -u +%Y%m%dT%H%M%SZ)
F="$OUT/goanime-$TS.dump"
docker compose exec -T db pg_dump -U "$POSTGRES_USER" -d "$POSTGRES_DB" -Fc --no-owner --no-privileges > "$F.part"
mv "$F.part" "$F"
( cd "$OUT" && sha256sum "$(basename "$F")" > "$(basename "$F").sha256" )
echo "$F ($(du -h "$F" | cut -f1))"
PD=${POSTER_DIR:-${APP_POSTER_UPLOAD_DIR:-media/uploads/posters}}
if [ -d "$PD" ]; then
  P="$OUT/goanime-$TS.posters.tar.gz"
  tar -czf "$P.part" -C "$PD" --exclude='.tmp-*' .
  mv "$P.part" "$P"
  ( cd "$OUT" && sha256sum "$(basename "$P")" > "$(basename "$P").sha256" )
  echo "$P ($(du -h "$P" | cut -f1), файлов: $(tar -tzf "$P" | grep -cE '\.(webp|jpg)$' || true))"
fi
AD=${AVATAR_DIR:-${APP_AVATAR_UPLOAD_DIR:-media/uploads/avatars}}
if [ -d "$AD" ]; then
  A="$OUT/goanime-$TS.avatars.tar.gz"
  tar -czf "$A.part" -C "$AD" --exclude='.tmp-*' .
  mv "$A.part" "$A"
  ( cd "$OUT" && sha256sum "$(basename "$A")" > "$(basename "$A").sha256" )
  echo "$A ($(du -h "$A" | cut -f1), файлов: $(tar -tzf "$A" | grep -cE '\.webp$' || true))"
fi
FD=${FRAME_DIR:-${APP_FRAME_UPLOAD_DIR:-media/uploads/frames}}
if [ -d "$FD" ]; then
  FR="$OUT/goanime-$TS.frames.tar.gz"
  tar -czf "$FR.part" -C "$FD" --exclude='.tmp-*' .
  mv "$FR.part" "$FR"
  ( cd "$OUT" && sha256sum "$(basename "$FR")" > "$(basename "$FR").sha256" )
  echo "$FR ($(du -h "$FR" | cut -f1), файлов: $(tar -tzf "$FR" | grep -cE '\.webp$' || true))"
fi
MD=${MEDIA_DIR:-${APP_MEDIA_DIR:-}}
if [ -n "$MD" ] && [ -d "$MD" ]; then
  M="$OUT/goanime-$TS.media"
  parts=()
  [ -d "$MD/hls" ] && parts+=(hls)
  [ "${BACKUP_MEDIA_SOURCES:-1}" = 1 ] && [ -d "$MD/sources" ] && parts+=(sources)
  if [ "${#parts[@]}" -gt 0 ]; then
    ( cd "$MD" && find "${parts[@]}" -type f ! -name '.tmp-*' ! -path '*/.tmp-*' -print0 | sort -z | xargs -0 -r sha256sum ) > "$M.sha256sums.part"
    tar -cf "$M.tar.part" -C "$MD" --exclude='.tmp-*' "${parts[@]}"
    mv "$M.sha256sums.part" "$M.sha256sums"
    mv "$M.tar.part" "$M.tar"
    ( cd "$OUT" && sha256sum "$(basename "$M.tar")" "$(basename "$M.sha256sums")" > "$(basename "$M.tar").sha256" )
    echo "$M.tar ($(du -h "$M.tar" | cut -f1), файлов: $(wc -l < "$M.sha256sums"))"
  fi
fi
KEEP=${BACKUP_KEEP:-3}
case "$KEEP" in ''|*[!0-9]*) echo "BACKUP_KEEP должен быть числом" >&2; exit 1;; esac
if [ "$KEEP" -gt 0 ]; then
  # Только файлы в корне каталога копий: служебный .tmp (и любые .tmp*) в ротацию не входят.
  ls -1t "$OUT"/goanime-*.dump 2>/dev/null | tail -n +"$((KEEP + 1))" | while read -r old; do
    case "$(basename "$(dirname "$old")")" in .tmp|.tmp*) continue ;; esac
    rm -f -- "$old" "$old.sha256" "${old%.dump}.posters.tar.gz" "${old%.dump}.posters.tar.gz.sha256" \
      "${old%.dump}.avatars.tar.gz" "${old%.dump}.avatars.tar.gz.sha256" \
      "${old%.dump}.frames.tar.gz" "${old%.dump}.frames.tar.gz.sha256" \
      "${old%.dump}.media.tar" "${old%.dump}.media.tar.sha256" "${old%.dump}.media.sha256sums"; echo "ротация: удалена $old"
  done
fi
# Размер — только файлы этой метки в корне каталога, без .tmp.
SIZE=$(find "$OUT" -maxdepth 1 -type f -name "goanime-$TS.*" -printf '%s\n' | awk '{s+=$1} END {print s+0}')
write_status "$(date +%s)" "" "$SIZE"
LOCAL_OK=1
echo "состояние: $STATUS (локальная копия OK)"

if [ "${BACKUP_OFFSITE:-0}" = 1 ]; then
  OFFSITE_SIZE=0
  OFFSITE_PREFIXES=""
  OFFSITE_OLDEST=""
  offsite_upload "$OUT" "$TS"
  write_status "" "" "" "$(date +%s)" "" "$OFFSITE_SIZE" "$OFFSITE_PREFIXES" "$OFFSITE_OLDEST"
  echo "состояние: $STATUS (off-site OK)"
fi
