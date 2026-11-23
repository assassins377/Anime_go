#!/usr/bin/env bash
# Аудит 2026-11-23, С3 (ADR 0071): Caddy из официального репозитория Cloudsmith вместо пакета Ubuntu (2.6.x).
# Запуск на сервере от root, вручную по RUNBOOK-audit-2026-11-23.md (deploy.sh его не вызывает):
#   deploy/server/caddy-upgrade.sh             — подключить репозиторий, обновить, проверить; провал → откат
#   deploy/server/caddy-upgrade.sh --rollback  — вернуть прошлую версию пакета и убрать репозиторий
# Переменные: SITE_DOMAIN (по умолчанию из /etc/caddy/site-domain.env), CADDY_AUTO_UPDATE=0 — не добавлять
# репозиторий в unattended-upgrades (тогда обновлять вручную: apt-get install caddy).
# Конфиг не меняется: /etc/caddy/Caddyfile — наш (--force-confold), drop-in'ы caddy.service остаются.
set -euo pipefail
KEY_URL=https://dl.cloudsmith.io/public/caddy/stable/gpg.key
KEY_FPR=65760C51EDEA2017CEA2CA15155B6D79CA56EA34
KEYRING=/usr/share/keyrings/caddy-stable-archive-keyring.gpg
LIST=/etc/apt/sources.list.d/caddy-stable.list
REPO="deb [signed-by=$KEYRING] https://dl.cloudsmith.io/public/caddy/stable/deb/debian any-version main"
UU_CONF=/etc/apt/apt.conf.d/52goanime-caddy-unattended
STATE=/var/lib/goanime/caddy-prev-version
CADDYFILE=/etc/caddy/Caddyfile
DOMAIN_FILE=/etc/caddy/site-domain.env

[ "$(id -u)" = 0 ] || { echo "нужен root" >&2; exit 1; }
export DEBIAN_FRONTEND=noninteractive
if [ -f "$DOMAIN_FILE" ]; then set -a; # shellcheck disable=SC1090
  . "$DOMAIN_FILE"; set +a; fi
: "${SITE_DOMAIN:?нет SITE_DOMAIN (и $DOMAIN_FILE)}"

health() { # Caddy активен, конфиг валиден, сайт отвечает по HTTPS через локальный Caddy
  systemctl is-active --quiet caddy &&
    caddy validate --config "$CADDYFILE" --adapter caddyfile >/dev/null 2>&1 &&
    curl -fsS -o /dev/null -m 15 --resolve "$SITE_DOMAIN:443:127.0.0.1" "https://$SITE_DOMAIN/livez"
}

rollback() {
  local prev
  prev=$(cat "$STATE" 2>/dev/null || true)
  [ -n "$prev" ] || { echo "нет $STATE — прошлая версия неизвестна (apt-cache policy caddy)" >&2; return 1; }
  rm -f "$LIST" "$UU_CONF"
  apt-get update -qq
  apt-get install -y -qq --allow-downgrades -o Dpkg::Options::=--force-confold "caddy=$prev"
  systemctl daemon-reload
  systemctl restart caddy
  sleep 2
  if health; then echo "откат: caddy $prev, сайт отвечает"; else echo "откат: caddy $prev, но проверка не прошла — journalctl -u caddy" >&2; return 1; fi
}

if [ "${1-}" = --rollback ]; then rollback; exit $?; fi

cur=$(dpkg-query -W -f='${Version}' caddy 2>/dev/null || true)
[ -n "$cur" ] || { echo "caddy не установлен пакетом — скрипт рассчитан на обновление" >&2; exit 1; }
health || { echo "Caddy/сайт не в порядке ДО обновления — сначала разобраться" >&2; exit 1; }
install -d -m 755 "$(dirname "$STATE")"
# Прошлую версию запоминаем только при первом запуске (повторный запуск не затирает «дистрибутивную»).
if [ ! -s "$STATE" ]; then printf '%s\n' "$cur" > "$STATE"; fi
echo "сейчас: caddy $cur ($(caddy version 2>/dev/null | cut -d' ' -f1))"

# 1. Ключ репозитория: скачать, сверить отпечаток, только потом положить в keyring.
tmp=$(mktemp -d); trap 'rm -rf "$tmp"' EXIT
curl -fsSL -m 30 "$KEY_URL" -o "$tmp/key.asc"
fpr=$(gpg --batch --show-keys --with-colons "$tmp/key.asc" 2>/dev/null | awk -F: '$1=="fpr"{print $10; exit}')
if [ "$fpr" != "$KEY_FPR" ]; then echo "отпечаток ключа Caddy не совпал: $fpr (ожидался $KEY_FPR) — стоп" >&2; exit 1; fi
gpg --batch --yes --dearmor -o "$tmp/keyring.gpg" "$tmp/key.asc"
install -m 644 "$tmp/keyring.gpg" "$KEYRING"
printf '%s\n' "$REPO" > "$LIST"; chmod 644 "$LIST"

# 2. Обновление. Наш Caddyfile — conffile пакета: оставить свой.
apt-get update -qq
cand=$(apt-cache policy caddy | awk '/Candidate:/{print $2}')
echo "кандидат: caddy $cand"
if ! apt-get install -y -qq -o Dpkg::Options::=--force-confold caddy; then
  echo "apt-get install caddy не удался — откат" >&2; rollback; exit 1
fi
systemctl daemon-reload
# restart, не reload: меняется бинарник.
systemctl restart caddy
sleep 3
if ! health; then
  echo "после обновления Caddy не прошёл проверку — откат" >&2
  journalctl -u caddy -n 30 --no-pager -o cat >&2 || true
  rollback; exit 1
fi
echo "готово: $(caddy version | cut -d' ' -f1), пакет $(dpkg-query -W -f='${Version}' caddy)"

# 3. Автообновления безопасности Caddy вместе с остальными (unattended-upgrades).
if [ "${CADDY_AUTO_UPDATE:-1}" = 1 ]; then
  printf '%s\n' '// goanime (ADR 0071): обновления Caddy из официального репозитория' \
    'Unattended-Upgrade::Origins-Pattern { "origin=cloudsmith/caddy/stable"; };' > "$UU_CONF"
  chmod 644 "$UU_CONF"
  echo "unattended-upgrades: добавлен источник Caddy ($UU_CONF)"
fi
