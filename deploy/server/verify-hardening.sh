#!/usr/bin/env bash
# Аудит 2026-11-23, С1 (ADR 0071): проверка песочницы goanime.service ДО установки на сервер.
# Запуск на сервере от root, вручную: bash deploy/server/verify-hardening.sh [путь к unit] (по умолчанию —
# goanime.service рядом со скриптом). Работающий сайт не трогается:
#  1. systemd-analyze verify + оценка exposure (security --offline);
#  2. временный unit (/run/systemd/system, исчезает при перезагрузке) с ТЕМИ ЖЕ строками [Service], но
#     ExecStart = bin/admin webp-selftest: WebP-кодировщик под MemoryDenyWriteExecute и SystemCallFilter;
#  3. второй временный unit: bin/web на 127.0.0.1:$CHECK_PORT, APP_ADMIN=false (без фоновых рассылок и
#     входа), без метрик — /livez, /readyz и публичные страницы; затем остановка.
# Ничего не пишет в БД, писем не отправляет. Итог — «ПЕСОЧНИЦА OK» или код 1 с причиной.
set -euo pipefail
HERE=$(cd "$(dirname "$0")" && pwd)
SRC_UNIT=${1:-$HERE/goanime.service}
APP_DIR=${APP_DIR:-/opt/anime_go}
CHECK_PORT=${CHECK_PORT:-18081}
RUN_DIR=/run/systemd/system
U1=goanime-hardening-selftest
U2=goanime-hardening-web

[ "$(id -u)" = 0 ] || { echo "нужен root" >&2; exit 1; }
[ -f "$SRC_UNIT" ] || { echo "нет $SRC_UNIT" >&2; exit 1; }
"$APP_DIR/bin/admin" commands 2>/dev/null | grep -qx webp-selftest ||
  { echo "в $APP_DIR/bin/admin нет webp-selftest — сначала задеплоить приложение (PR аудита, часть app)" >&2; exit 1; }
if ss -ltn "sport = :$CHECK_PORT" | grep -q LISTEN; then echo "порт $CHECK_PORT занят — CHECK_PORT=…" >&2; exit 1; fi

cleanup() {
  systemctl stop "$U1" "$U2" >/dev/null 2>&1 || true
  rm -f "$RUN_DIR/$U1.service" "$RUN_DIR/$U2.service"
  systemctl daemon-reload || true
  systemctl reset-failed "$U1" "$U2" >/dev/null 2>&1 || true
}
trap cleanup EXIT

# Unit для проверки: всё из [Service], кроме ExecStart/Restart*/SyslogIdentifier; [Install] не нужен.
mkunit() { # $1 имя, $2 Type, $3… ExecStart
  local name=$1 type=$2; shift 2
  {
    sed -n '/^\[Unit\]/,/^\[Service\]/p' "$SRC_UNIT" | sed '$d'
    echo "[Service]"
    sed -n '/^\[Service\]/,/^\[Install\]/p' "$SRC_UNIT" | sed '1d;$d' |
      grep -vE '^(ExecStart|Restart|RestartSec|SyslogIdentifier|Type)='
    echo "Type=$type"
    echo "Restart=no"
    echo "SyslogIdentifier=$name"
    echo "ExecStart=$*"
  } > "$RUN_DIR/$name.service"
}

fail=0
echo "== 1. systemd-analyze"
systemd-analyze verify "$SRC_UNIT" 2>&1 | grep -v 'Unknown key name' || true
systemd-analyze security --offline=yes "$SRC_UNIT" 2>/dev/null | tail -1 || true

echo "== 2. webp-selftest в песочнице"
mkunit "$U1" oneshot "$APP_DIR/bin/admin webp-selftest"
systemctl daemon-reload
if systemctl start "$U1"; then
  sleep 1
  journalctl -u "$U1" -o cat --no-pager -n 5 | grep -m1 'webp-selftest: ok' || { echo "нет «webp-selftest: ok»" >&2; fail=1; }
else
  echo "webp-selftest упал под песочницей:" >&2; journalctl -u "$U1" -o cat --no-pager -n 20 >&2; fail=1
fi

echo "== 3. bin/web в песочнице на 127.0.0.1:$CHECK_PORT"
# APP_ADMIN=false требует убрать и настройки, допустимые только с админкой (ключи доступа, ADR 0023).
mkunit "$U2" simple "/usr/bin/env -u APP_WEBAUTHN_RP_ID -u APP_WEBAUTHN_ORIGINS -u APP_ADMIN_PASSKEY_REQUIRED APP_ADDR=127.0.0.1:$CHECK_PORT APP_METRICS_ADDR= APP_ADMIN=false $APP_DIR/bin/web"
systemctl daemon-reload
systemctl start "$U2"
ok=0
for _ in $(seq 1 30); do
  if curl -fs -o /dev/null -m 3 "http://127.0.0.1:$CHECK_PORT/readyz"; then ok=1; break; fi
  sleep 1
done
if [ "$ok" = 1 ]; then
  # shellcheck source=../../scripts/lib-age-confirm.sh disable=SC1091
  . "$(dirname "$0")/../../scripts/lib-age-confirm.sh"
  AGE_JAR=$(mktemp)
  if ! age_confirm "http://127.0.0.1:$CHECK_PORT" "$AGE_JAR"; then
    echo "не удалось подтвердить возраст" >&2; fail=1
  fi
  for p in /livez /readyz / /catalog /genres; do
    code=$(curl -s -o /dev/null -m 10 -w '%{http_code}' -b "$AGE_JAR" "http://127.0.0.1:$CHECK_PORT$p")
    echo "  $code $p"; [ "$code" = 200 ] || fail=1
  done
  rm -f "$AGE_JAR"
  echo "  пик памяти: $(systemctl show -p MemoryPeak --value "$U2" 2>/dev/null || echo ?) байт; задач: $(systemctl show -p TasksCurrent --value "$U2")"
else
  echo "bin/web не стал готов под песочницей:" >&2; fail=1
  journalctl _SYSTEMD_INVOCATION_ID="$(systemctl show -p InvocationID --value "$U2")" -o cat --no-pager -n 20 >&2
fi
# Только журнал этого запуска (прошлые проверки с тем же именем unit не в счёт).
inv=$(systemctl show -p InvocationID --value "$U2")
if journalctl _SYSTEMD_INVOCATION_ID="$inv" -o cat --no-pager | grep -iE 'operation not permitted|bad system call|SIGSYS|panic|fatal' >&2; then fail=1; fi
systemctl stop "$U2" || true

if [ "$fail" = 0 ]; then echo "ПЕСОЧНИЦА OK — unit можно ставить (deploy.sh)"; else echo "ПЕСОЧНИЦА: ПРОВАЛ — unit не ставить, см. выше" >&2; fi
exit "$fail"
