#!/usr/bin/env bash
# Ежемесячное обновление локальной GeoIP-базы DB-IP «IP to Country Lite» (ADR 0022).
# Скачивает MMDB с официальной страницы DB-IP, сверяет MD5/SHA1 несжатого файла (как на странице),
# проверяет размер и bin/admin geoip-check, атомарно заменяет базу и перезапускает приложение.
# Адрес зрителя никуда не отправляется: качается только сам файл базы. При провале прежний
# файл не трогается. Состояние для метрик — GEOIP_STATUS_FILE (textfile Prometheus) и копия
# в GEOIP_TEXTFILE_DIR (коллектор node_exporter).
# Использование: scripts/update-geoip.sh
set -euo pipefail
umask 077

GEOIP_DIR=${GEOIP_DIR:-/opt/anime_go/geoip}
GEOIP_DB=${GEOIP_DB:-$GEOIP_DIR/dbip-country-lite.mmdb}
GEOIP_NEW=${GEOIP_NEW:-$GEOIP_DIR/.dbip-country-lite.mmdb.new}
STATUS=${GEOIP_STATUS_FILE:-/var/lib/goanime/geoip.prom}
TEXTFILE_DIR=${GEOIP_TEXTFILE_DIR:-}
ADMIN_BIN=${ADMIN_BIN:-/opt/anime_go/bin/admin}
ENV_FILE=${ENV_FILE:-/opt/anime_go/.env}
PAGE_URL=${GEOIP_PAGE_URL:-https://db-ip.com/db/download/ip-to-country-lite}
DOWNLOAD_URL=${GEOIP_DOWNLOAD_URL:-}
RESTART=${GEOIP_RESTART:-systemctl restart goanime}
MIN_BYTES=${GEOIP_MIN_BYTES:-2000000}
MAX_BYTES=${GEOIP_MAX_BYTES:-40000000}
# Проверочные адреса: общеизвестные резолверы (не адреса зрителей). Можно переопределить.
CHECK_IPS=${GEOIP_CHECK_IPS:-8.8.8.8=US 77.88.8.8=RU}

# read_metric <имя> — прежнее значение из файла состояния (0, если нет).
read_metric() {
  local v=0
  if [ -f "$STATUS" ]; then
    v=$(awk -v n="$1" '$1==n{print $2}' "$STATUS" 2>/dev/null || true)
  fi
  printf '%s' "${v:-0}"
}

# write_status <успех> <провал> <размер> — пустой аргумент сохраняет прежнее значение.
write_status() {
  local ok fail size
  ok=$(read_metric goanime_geoip_last_success_timestamp_seconds)
  fail=$(read_metric goanime_geoip_last_failure_timestamp_seconds)
  size=$(read_metric goanime_geoip_last_size_bytes)
  ok=${1:-$ok}; fail=${2:-$fail}; size=${3:-$size}
  ok=${ok:-0}; fail=${fail:-0}; size=${size:-0}
  mkdir -p "$(dirname "$STATUS")"
  {
    echo "# HELP goanime_geoip_last_success_timestamp_seconds Время последнего успешного обновления GeoIP-базы (unix)."
    echo "# TYPE goanime_geoip_last_success_timestamp_seconds gauge"
    echo "goanime_geoip_last_success_timestamp_seconds $ok"
    echo "# HELP goanime_geoip_last_failure_timestamp_seconds Время последнего провала scripts/update-geoip.sh (unix)."
    echo "# TYPE goanime_geoip_last_failure_timestamp_seconds gauge"
    echo "goanime_geoip_last_failure_timestamp_seconds $fail"
    echo "# HELP goanime_geoip_last_size_bytes Размер последней успешной GeoIP-базы, байт."
    echo "# TYPE goanime_geoip_last_size_bytes gauge"
    echo "goanime_geoip_last_size_bytes $size"
  } > "$STATUS.part"
  chmod 644 "$STATUS.part"
  mv -f "$STATUS.part" "$STATUS"
  if [ -n "$TEXTFILE_DIR" ] && [ -d "$TEXTFILE_DIR" ]; then
    cp -f "$STATUS" "$TEXTFILE_DIR/goanime_geoip.prom"
    chmod 644 "$TEXTFILE_DIR/goanime_geoip.prom"
  fi
}

INSTALLED=0
on_fail() {
  local rc=$?
  rm -rf "${WORK:-}"
  rm -f "$GEOIP_NEW"
  if [ "$rc" -ne 0 ]; then
    write_status "" "$(date +%s)" "" || true
    if [ "$INSTALLED" = 1 ]; then
      echo "geoip ПРОВАЛЕН (код $rc): новый файл уже на месте, проверьте перезапуск и метрики" >&2
    else
      echo "geoip ПРОВАЛЕН (код $rc): прежний файл не изменён" >&2
    fi
  fi
}
trap on_fail EXIT

command -v curl >/dev/null || { echo "geoip: нет curl" >&2; exit 1; }
command -v sha1sum >/dev/null || { echo "geoip: нет sha1sum" >&2; exit 1; }
command -v md5sum >/dev/null || { echo "geoip: нет md5sum" >&2; exit 1; }
command -v gunzip >/dev/null || { echo "geoip: нет gunzip" >&2; exit 1; }
command -v python3 >/dev/null || { echo "geoip: нет python3" >&2; exit 1; }

install -d -m 755 "$GEOIP_DIR"
WORK=$(mktemp -d)

curl -fsSL --retry 3 --retry-delay 2 --max-time 60 \
  -A "goanime-geoip-update/1 (local MMDB; +https://lainlinux.ru)" \
  -o "$WORK/page.html" "$PAGE_URL"

# Контрольные суммы на странице DB-IP — для несжатого MMDB; ссылка на .mmdb.gz в той же карточке.
eval "$(python3 - "$WORK/page.html" << 'PY'
import re, sys
html = open(sys.argv[1], encoding="utf-8", errors="replace").read()
m = re.search(
    r"<dd>\s*MMDB\s*</dd>(.*?)https://download\.db-ip\.com/free/dbip-country-lite-\d{4}-\d{2}\.mmdb\.gz",
    html,
    re.S | re.I,
)
if not m:
    sys.stderr.write("geoip: на странице DB-IP нет блока MMDB с ссылкой и суммами\n")
    sys.exit(1)
block = m.group(0)
md5 = re.search(r"MD5SUM</dt>\s*<dd[^>]*>\s*([0-9a-f]{32})", block, re.I)
sha1 = re.search(r"SHA1SUM</dt>\s*<dd[^>]*>\s*([0-9a-f]{40})", block, re.I)
url = re.search(r"https://download\.db-ip\.com/free/dbip-country-lite-\d{4}-\d{2}\.mmdb\.gz", block)
if not (md5 and sha1 and url):
    sys.stderr.write("geoip: не разобрали MD5/SHA1/URL блока MMDB\n")
    sys.exit(1)
print(f"PAGE_MD5={md5.group(1)}")
print(f"PAGE_SHA1={sha1.group(1)}")
print(f"PAGE_URL_DL={url.group(0)}")
PY
)"

DL=${DOWNLOAD_URL:-$PAGE_URL_DL}
echo "geoip: скачиваю $DL"

curl -fsSL --retry 3 --retry-delay 2 --max-time 180 \
  -A "goanime-geoip-update/1 (local MMDB; +https://lainlinux.ru)" \
  -o "$WORK/db.mmdb.gz" "$DL"

gunzip -c "$WORK/db.mmdb.gz" > "$GEOIP_NEW"
chmod 644 "$GEOIP_NEW"
if [ "$(id -u)" = 0 ]; then
  chown root:root "$GEOIP_NEW"
fi

BYTES=$(wc -c < "$GEOIP_NEW" | tr -d ' ')
if [ "$BYTES" -lt "$MIN_BYTES" ] || [ "$BYTES" -gt "$MAX_BYTES" ]; then
  echo "geoip: размер $BYTES байт вне допуска $MIN_BYTES–$MAX_BYTES" >&2
  rm -f "$GEOIP_NEW"
  exit 1
fi

GOT_SHA1=$(sha1sum "$GEOIP_NEW" | awk '{print $1}')
GOT_MD5=$(md5sum "$GEOIP_NEW" | awk '{print $1}')
if [ "$GOT_SHA1" != "$PAGE_SHA1" ] || [ "$GOT_MD5" != "$PAGE_MD5" ]; then
  echo "geoip: контрольная сумма не совпала (SHA1/MD5 несжатого файла)" >&2
  rm -f "$GEOIP_NEW"
  exit 1
fi

if [ ! -x "$ADMIN_BIN" ]; then
  echo "geoip: нет исполняемого $ADMIN_BIN" >&2
  rm -f "$GEOIP_NEW"
  exit 1
fi
# shellcheck disable=SC2086
"$ADMIN_BIN" geoip-check "$GEOIP_NEW" $CHECK_IPS

CHANGED=1
if [ -f "$GEOIP_DB" ]; then
  OLD_SHA=$(sha1sum "$GEOIP_DB" | awk '{print $1}')
  if [ "$OLD_SHA" = "$GOT_SHA1" ]; then
    CHANGED=0
  fi
fi

# Атомарно на той же ФС, не перезаписывать открытый mmap-файл на месте (ADR 0022).
mv -f "$GEOIP_NEW" "$GEOIP_DB"
chmod 644 "$GEOIP_DB"
INSTALLED=1

# Если приложение ещё без APP_GEOIP_DB, а база уже на месте — дописать путь (содержимое .env не печатаем).
if [ -f "$ENV_FILE" ] && ! grep -q '^APP_GEOIP_DB=' "$ENV_FILE"; then
  printf '\nAPP_GEOIP_DB=%s\n' "$GEOIP_DB" >> "$ENV_FILE"
  chmod 600 "$ENV_FILE"
  echo "geoip: в $ENV_FILE добавлен APP_GEOIP_DB"
  CHANGED=1
fi

if [ "$CHANGED" = 1 ] && [ -n "$RESTART" ]; then
  # База уже на месте: сбой перезапуска не откатывает файл и не считается провалом обновления.
  # shellcheck disable=SC2086
  if ! $RESTART; then
    echo "geoip: база установлена, но перезапуск приложения не удался — выполните systemctl restart goanime" >&2
  fi
fi

write_status "$(date +%s)" "" "$BYTES"
echo "geoip: установлено $GEOIP_DB ($BYTES байт, SHA1 $GOT_SHA1), перезапуск=$CHANGED"
