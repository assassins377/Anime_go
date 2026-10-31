#!/usr/bin/env bash
# Установка релиза на сервере (вызывает deploy.sh): deploy/server/install.sh <каталог распакованного релиза>
# Релиз — единый комплект. Версионируется (снимок в .prev/ до установки, полный откат при провале):
#   APP_DIR/{bin,web,config,scripts,deploy,docker-compose.yml,RELEASE}, $UNIT (systemd), $CADDYFILE.
# Не версионируется (неизменяемая инфраструктура/данные): .env, .env.migrate, backups/, media/, тома docker (pgdata).
# Миграции БД — только вперёд (откат их не трогает).
# Срок хранения журналов (ADR 0009) — конфиги journald, logrotate, rsyslog — тоже вне релиза (не откатываются).
# Переопределения для тестов: MEDIA_OWNER (пусто — без chown) MAINT_BIN APP_DIR UNIT CADDYFILE SYSTEMCTL COMPOSE CADDY MIGRATE SMOKE LOCAL_URL PUBLIC_URL NO_ROLLBACK
#   JOURNALD_DROPIN LOGROTATE_CONF LOGROTATE RSYSLOG_DIR RSYSLOGD CADDY_LOG
set -euo pipefail
SRC=$(cd "${1:?каталог релиза}" && pwd)
APP_DIR=${APP_DIR:-/opt/anime_go}
UNIT=${UNIT:-/etc/systemd/system/goanime.service}
CADDYFILE=${CADDYFILE:-/etc/caddy/Caddyfile}
SYSTEMCTL=${SYSTEMCTL:-systemctl}
COMPOSE=${COMPOSE:-docker compose}
CADDY=${CADDY:-caddy}
MIGRATE=${MIGRATE:-./bin/migrate}
SMOKE=${SMOKE:-scripts/smoke.sh}
LOCAL_URL=${LOCAL_URL:-http://127.0.0.1:8081}
PUBLIC_URL=${PUBLIC_URL:-https://hentaiplus.com.ru}
NO_ROLLBACK=${NO_ROLLBACK:-0}
MEDIA_OWNER=${MEDIA_OWNER-goanime}
MAINT_BIN=${MAINT_BIN:-/usr/local/lib/goanime/maintenance.sh}
JOURNALD_DROPIN=${JOURNALD_DROPIN:-/etc/systemd/journald.conf.d/60-goanime-retention.conf}
LOGROTATE_CONF=${LOGROTATE_CONF:-/etc/logrotate.d/goanime}
LOGROTATE=${LOGROTATE:-logrotate}
RSYSLOG_DIR=${RSYSLOG_DIR:-/etc/rsyslog.d}
RSYSLOGD=${RSYSLOGD:-rsyslogd}
CADDY_LOG=${CADDY_LOG:-/var/log/caddy/goanime.log}
UNIT_DIR=$(dirname "$UNIT")
ITEMS=(bin web config scripts deploy docker-compose.yml RELEASE)
cd "$APP_DIR"

sha() { if [ -f "$1" ]; then sha256sum "$1" | cut -d' ' -f1; else echo none; fi; }
manifest() { # $1 — каталог комплекта (содержит app/ и infra/)
  local d=$1
  {
    echo "release: $(cat "$d/app/RELEASE" 2>/dev/null || echo unknown)"
    echo "created: $(date -u +%Y-%m-%dT%H:%M:%SZ)"
    (cd "$d" && find app infra -type f ! -name MANIFEST -print0 | sort -z | xargs -0 -r sha256sum)
  } > "$d/MANIFEST"
}
snapshot() { # текущий установленный комплект → $1
  local d=$1; rm -rf "$d"; mkdir -p "$d/app" "$d/infra"
  for i in "${ITEMS[@]}"; do [ -e "$i" ] && cp -a "$i" "$d/app/"; done
  [ -f "$UNIT" ] && cp -a "$UNIT" "$d/infra/goanime.service"
  [ -f "$CADDYFILE" ] && cp -a "$CADDYFILE" "$d/infra/Caddyfile"
  manifest "$d"
}
# Постеры до перехода на WebP (ADR 0008): bin/admin posters-webp до перезапуска приложения
# (новое приложение загружает ключи при старте). Нет команды или bin/admin — пропуск.
convert_posters() {
  [ -x bin/admin ] && bin/admin commands 2>/dev/null | grep -qx posters-webp || return 0
  ( set -a; . ./.env.migrate; set +a; APP_POSTER_UPLOAD_DIR="$APP_DIR/media/uploads/posters" bin/admin posters-webp ) </dev/null || return 1
  if [ -n "$MEDIA_OWNER" ]; then chown -R "$MEDIA_OWNER:$MEDIA_OWNER" media/uploads/posters; fi
}
# put_conf <исходник> <назначение>: ставит файл, если он отличается; 0 — установлен заново.
put_conf() {
  [ -f "$1" ] || { echo "нет $1 в релизе" >&2; return 1; }
  [ "$(sha "$1")" = "$(sha "$2")" ] && return 1
  install -D -m 644 "$1" "$2"
}
# Срок хранения журналов 15 дней (ADR 0009). Службы перезапускаются только при изменении конфига.
# Сбой — предупреждение: релиз приложения от этого не зависит, но обещание /privacy надо довести вручную.
install_log_retention() {
  local w=0
  # Caddy 2.6 с roll_disabled открывает файл уже при `caddy validate` (от root) и создал бы его root:600 —
  # тогда сам Caddy (пользователь caddy) не смог бы писать. Создаём заранее от имени caddy.
  if [ ! -e "$CADDY_LOG" ] && id caddy >/dev/null 2>&1; then
    install -D -o caddy -g caddy -m 640 /dev/null "$CADDY_LOG" || w=1
  fi
  if put_conf deploy/server/journald-goanime.conf "$JOURNALD_DROPIN"; then
    $SYSTEMCTL restart systemd-journald </dev/null || w=1
  fi
  if put_conf deploy/server/logrotate-goanime "$LOGROTATE_CONF"; then
    $LOGROTATE -d "$LOGROTATE_CONF" >/dev/null 2>&1 </dev/null || { echo "logrotate: ошибка в $LOGROTATE_CONF" >&2; w=1; }
  fi
  # rsyslog есть не на каждом сервере; если есть — сообщения goanime/caddy в syslog не дублируются.
  if [ -d "$RSYSLOG_DIR" ] && command -v "$RSYSLOGD" >/dev/null 2>&1; then
    if put_conf deploy/server/rsyslog-goanime.conf "$RSYSLOG_DIR/10-goanime.conf"; then
      if $RSYSLOGD -N1 >/dev/null 2>&1 </dev/null; then
        $SYSTEMCTL restart rsyslog </dev/null || w=1
      else
        echo "rsyslog: конфигурация не прошла проверку, $RSYSLOG_DIR/10-goanime.conf убран" >&2
        rm -f "$RSYSLOG_DIR/10-goanime.conf"; w=1
      fi
    fi
  fi
  [ "$w" = 0 ] || echo "предупреждение: срок хранения журналов (ADR 0009) применён не полностью — runbook «Журналы»" >&2
}
reload_caddy() {
  $CADDY validate --config "$CADDYFILE" --adapter caddyfile >/dev/null </dev/null &&
    { $SYSTEMCTL reload caddy </dev/null || $SYSTEMCTL restart caddy </dev/null; }
}

# 1. Снимок прошлого комплекта.
snapshot .prev.new
rm -rf .prev && mv .prev.new .prev
OLD_UNIT=$(sha "$UNIT"); OLD_CADDY=$(sha "$CADDYFILE"); OLD_COMPOSE=$(sha docker-compose.yml)

# 2. Установка нового.
for i in "${ITEMS[@]}"; do
  [ -e "$SRC/$i" ] || continue
  rm -rf "$i"; cp -a "$SRC/$i" .
done
install -m 644 deploy/server/goanime.service "$UNIT"
install -m 644 deploy/server/Caddyfile "$CADDYFILE"
# Обслуживание по таймеру (bin/admin cleanup + audit-purge) и каталог постеров из админки (ADR 0008).
install -m 644 deploy/server/goanime-maintenance.service deploy/server/goanime-maintenance.timer "$UNIT_DIR/"
# Обёртка таймера — вне релиза (не откатывается): пропускает команды, которых нет в bin/admin.
install -D -m 755 deploy/server/maintenance.sh "$MAINT_BIN"
install_log_retention
mkdir -p media/uploads/posters
if [ -n "$MEDIA_OWNER" ]; then
  chown "$MEDIA_OWNER:$MEDIA_OWNER" media/uploads media/uploads/posters && chmod 750 media/uploads media/uploads/posters
fi
snapshot .current.new && rm -rf .current && mv .current.new .current  # манифест установленного комплекта
ok=1
# Цепочка через && (set -e внутри списков с || не действует).
$SYSTEMCTL daemon-reload </dev/null &&
  $COMPOSE up -d --wait db </dev/null &&
  { chown root:root .env 2>/dev/null || true; } && chmod 600 .env &&  # приложению файл не нужен: переменные даёт systemd
  { test -f .env.migrate || { echo "нет $APP_DIR/.env.migrate (MIGRATE_DATABASE_URL)" >&2; false; }; } &&
  ( set -a; . ./.env; . ./.env.migrate; set +a; $MIGRATE up ) </dev/null &&
  { convert_posters || echo "предупреждение: постеры не переведены в WebP (старые .jpg продолжают отдаваться)" >&2; } &&
  { $SYSTEMCTL enable goanime >/dev/null 2>&1 </dev/null || true; } &&
  $SYSTEMCTL restart goanime </dev/null &&
  { $SYSTEMCTL enable --now goanime-maintenance.timer >/dev/null 2>&1 </dev/null || echo "предупреждение: таймер обслуживания не включён" >&2; } &&
  reload_caddy || ok=0

# 3. Решающие проверки на сервере: loopback (провал → откат), затем HTTPS через Caddy.
if [ "$ok" = 1 ] && $SMOKE "$LOCAL_URL" </dev/null; then
  if SMOKE_READY_TIMEOUT=30 SMOKE_RETRIES=3 $SMOKE "$PUBLIC_URL" </dev/null; then
    echo "релиз установлен: $(cat RELEASE 2>/dev/null || echo unknown)"
    exit 0
  fi
  echo "ДЕПЛОЙ ПРОВАЛЕН: приложение отвечает на $LOCAL_URL, но не через Caddy/HTTPS (проверка с сервера)" >&2
  # Caddyfile — часть комплекта: если он менялся, откатываем весь комплект.
  [ "$(sha "$CADDYFILE")" = "$OLD_CADDY" ] && exit 1
fi
echo "ДЕПЛОЙ ПРОВАЛЕН: релиз не прошёл установку/проверку готовности. Последние строки журнала:" >&2
journalctl -u goanime -n 30 --no-pager -o cat >&2 </dev/null || true
if [ "$NO_ROLLBACK" = 1 ] || [ ! -d .prev/app/bin ]; then
  echo "откат не выполнялся (NO_ROLLBACK=1 или нет .prev/)" >&2
  exit 1
fi

# 4. Полный откат комплекта.
echo "ОТКАТ: возвращаю прошлый комплект из .prev/ ($(head -1 .prev/MANIFEST)); миграции БД не откатываются (forward-only)" >&2
NEW_UNIT=$(sha "$UNIT"); NEW_CADDY=$(sha "$CADDYFILE"); NEW_COMPOSE=$(sha docker-compose.yml)
for i in "${ITEMS[@]}"; do
  rm -rf "$i"
  [ -e ".prev/app/$i" ] && cp -a ".prev/app/$i" .
done
[ -f .prev/infra/goanime.service ] && cp -a .prev/infra/goanime.service "$UNIT"
[ -f .prev/infra/Caddyfile ] && cp -a .prev/infra/Caddyfile "$CADDYFILE"
rc=0
if [ "$NEW_UNIT" != "$OLD_UNIT" ]; then echo "откат: unit изменён → daemon-reload" >&2; $SYSTEMCTL daemon-reload </dev/null || rc=1; fi
if [ "$NEW_CADDY" != "$OLD_CADDY" ]; then echo "откат: Caddyfile изменён → validate + reload" >&2; reload_caddy || rc=1; fi
if [ "$NEW_COMPOSE" != "$OLD_COMPOSE" ]; then
  # Только сервис db, без down/-v: том pgdata сохраняется; контейнер пересоздаётся лишь если конфигурация отличается.
  echo "откат: docker-compose.yml изменён → compose up -d db" >&2; $COMPOSE up -d --wait db </dev/null || rc=1
fi
$SYSTEMCTL restart goanime </dev/null || rc=1
# Сверка с манифестом прошлого комплекта.
snapshot .rollback-check
if diff <(tail -n +3 .prev/MANIFEST) <(tail -n +3 .rollback-check/MANIFEST) >/dev/null; then
  echo "откат: все файлы совпадают с манифестом .prev/MANIFEST" >&2
else
  echo "откат: РАСХОЖДЕНИЕ с .prev/MANIFEST:" >&2
  diff <(tail -n +3 .prev/MANIFEST) <(tail -n +3 .rollback-check/MANIFEST) >&2 || true
  rc=1
fi
rm -rf .rollback-check
if [ "$rc" = 0 ] && $SMOKE "$LOCAL_URL" </dev/null; then
  echo "откат выполнен, прошлый релиз отвечает" >&2
else
  echo "откат выполнен с ошибками или прошлый релиз не прошёл проверку — нужна ручная починка" >&2
fi
exit 1
