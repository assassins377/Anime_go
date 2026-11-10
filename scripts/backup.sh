#!/usr/bin/env bash
# Резервная копия БД: pg_dump -Fc из контейнера docker compose → backups/goanime-<UTC>.dump + .sha256,
# и загруженных постеров (ADR 0008): каталог POSTER_DIR (по умолчанию APP_POSTER_UPLOAD_DIR или media/uploads/posters,
# если есть) → backups/goanime-<UTC>.posters.tar.gz + .sha256 (без недописанных .tmp-*);
# и видео (ADR 0011/0012): MEDIA_DIR (по умолчанию APP_MEDIA_DIR) — каталоги hls/ и sources/ →
# backups/goanime-<UTC>.media.tar + .sha256 и опись goanime-<UTC>.media.sha256sums (sha256 каждого файла).
# Видео уже сжато — tar без gzip. BACKUP_MEDIA_SOURCES=0 — без исходников (только HLS).
# Порядок: сначала БД, затем файлы — HLS, появившийся после дампа, в копии лишний, но не мешает;
# проверка ссылок БД → файлы — в scripts/restore-test.sh.
# Использование: scripts/backup.sh [каталог]   (по умолчанию backups/, в .gitignore)
# Ротация: хранится BACKUP_KEEP последних копий (по умолчанию 7); 0 — не удалять.
# Состояние для метрик (L3 O4, ADR 0028): BACKUP_STATUS_FILE (по умолчанию APP_BACKUP_STATUS_FILE из .env,
# иначе <каталог>/goanime_backup.prom) — textfile Prometheus: время последнего успеха и провала, размер копии.
# Пишется атомарно (0644): успех — в конце, провал — при любом ненулевом выходе (время успеха сохраняется).
set -euo pipefail
cd "$(dirname "$0")/.."
set -a; [ -f .env ] && . ./.env; set +a
OUT=${1:-backups}
mkdir -p "$OUT"
STATUS=${BACKUP_STATUS_FILE:-${APP_BACKUP_STATUS_FILE:-$OUT/goanime_backup.prom}}
# write_status <успех unix|""> <провал unix|""> <размер|"">: пустое — прежнее значение из файла.
write_status() {
  local ok=0 fail=0 size=0
  if [ -f "$STATUS" ]; then
    ok=$(awk '$1=="goanime_backup_last_success_timestamp_seconds"{print $2}' "$STATUS" 2>/dev/null || true)
    fail=$(awk '$1=="goanime_backup_last_failure_timestamp_seconds"{print $2}' "$STATUS" 2>/dev/null || true)
    size=$(awk '$1=="goanime_backup_last_size_bytes"{print $2}' "$STATUS" 2>/dev/null || true)
  fi
  ok=${1:-${ok:-0}}; fail=${2:-${fail:-0}}; size=${3:-${size:-0}}
  mkdir -p "$(dirname "$STATUS")"
  {
    echo "# HELP goanime_backup_last_success_timestamp_seconds Время последней успешной резервной копии (unix)."
    echo "# TYPE goanime_backup_last_success_timestamp_seconds gauge"
    echo "goanime_backup_last_success_timestamp_seconds $ok"
    echo "# HELP goanime_backup_last_failure_timestamp_seconds Время последнего провала scripts/backup.sh (unix)."
    echo "# TYPE goanime_backup_last_failure_timestamp_seconds gauge"
    echo "goanime_backup_last_failure_timestamp_seconds $fail"
    echo "# HELP goanime_backup_last_size_bytes Размер последней успешной копии, байт."
    echo "# TYPE goanime_backup_last_size_bytes gauge"
    echo "goanime_backup_last_size_bytes $size"
  } > "$STATUS.part"
  chmod 644 "$STATUS.part"
  mv -f "$STATUS.part" "$STATUS"
}
on_exit() {
  local rc=$?
  if [ "$rc" -ne 0 ]; then
    write_status "" "$(date +%s)" "" || true
    echo "бэкап ПРОВАЛЕН (код $rc): $STATUS" >&2
  fi
}
trap on_exit EXIT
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
MD=${MEDIA_DIR:-${APP_MEDIA_DIR:-}}
if [ -n "$MD" ] && [ -d "$MD" ]; then
  M="$OUT/goanime-$TS.media"
  parts=()
  [ -d "$MD/hls" ] && parts+=(hls)
  [ "${BACKUP_MEDIA_SOURCES:-1}" = 1 ] && [ -d "$MD/sources" ] && parts+=(sources)
  if [ "${#parts[@]}" -gt 0 ]; then
    # Опись: sha256 каждого файла (без временных .tmp-* и недособранных каталогов воркера).
    ( cd "$MD" && find "${parts[@]}" -type f ! -name '.tmp-*' ! -path '*/.tmp-*' -print0 | sort -z | xargs -0 -r sha256sum ) > "$M.sha256sums.part"
    tar -cf "$M.tar.part" -C "$MD" --exclude='.tmp-*' "${parts[@]}"
    mv "$M.sha256sums.part" "$M.sha256sums"
    mv "$M.tar.part" "$M.tar"
    ( cd "$OUT" && sha256sum "$(basename "$M.tar")" "$(basename "$M.sha256sums")" > "$(basename "$M.tar").sha256" )
    echo "$M.tar ($(du -h "$M.tar" | cut -f1), файлов: $(wc -l < "$M.sha256sums"))"
  fi
fi
KEEP=${BACKUP_KEEP:-7}
case "$KEEP" in ''|*[!0-9]*) echo "BACKUP_KEEP должен быть числом" >&2; exit 1;; esac
if [ "$KEEP" -gt 0 ]; then
  ls -1t "$OUT"/goanime-*.dump 2>/dev/null | tail -n +"$((KEEP + 1))" | while read -r old; do
    rm -f -- "$old" "$old.sha256" "${old%.dump}.posters.tar.gz" "${old%.dump}.posters.tar.gz.sha256" \
      "${old%.dump}.media.tar" "${old%.dump}.media.tar.sha256" "${old%.dump}.media.sha256sums"; echo "ротация: удалена $old"
  done
fi
# Успех: время и размер копии этого запуска.
SIZE=$(find "$OUT" -maxdepth 1 -type f -name "goanime-$TS.*" -printf '%s\n' | awk '{s+=$1} END {print s+0}')
write_status "$(date +%s)" "" "$SIZE"
echo "состояние: $STATUS"
