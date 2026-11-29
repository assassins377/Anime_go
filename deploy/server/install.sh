#!/usr/bin/env bash
# Установка релиза на сервере (вызывает deploy.sh): deploy/server/install.sh <каталог распакованного релиза>
# Релиз — единый комплект. Версионируется (снимок в .prev/ до установки, полный откат при провале):
#   APP_DIR/{bin,web,config,scripts,deploy,docker-compose.yml,RELEASE}, $UNIT (systemd), $CADDYFILE.
# Не версионируется (неизменяемая инфраструктура/данные): .env, .env.migrate, backups/, media/, тома docker (pgdata).
# Миграции БД — только вперёд (откат их не трогает).
# Срок хранения журналов (ADR 0009) — конфиги journald, logrotate, rsyslog — тоже вне релиза (не откатываются).
# Переопределения для тестов: MEDIA_OWNER (пусто — без chown) MEDIA_GROUP (пусто — без пользователя/группы media-worker) WORKER_UNIT MAINT_BIN APP_DIR UNIT CADDYFILE SYSTEMCTL COMPOSE CADDY MIGRATE SMOKE LOCAL_URL PUBLIC_URL NO_ROLLBACK
#   CADDY_ADMIN_DROPIN JOURNALD_DROPIN LOGROTATE_CONF LOGROTATE RSYSLOG_DIR RSYSLOGD CADDY_LOG STATE_DIR PROM_RULES PROMTOOL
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
PUBLIC_URL=${PUBLIC_URL:-}
NO_ROLLBACK=${NO_ROLLBACK:-0}
MEDIA_OWNER=${MEDIA_OWNER-goanime}
MEDIA_GROUP=${MEDIA_GROUP-goanime-media}
MAINT_BIN=${MAINT_BIN:-/usr/local/lib/goanime/maintenance.sh}
JOURNALD_DROPIN=${JOURNALD_DROPIN:-/etc/systemd/journald.conf.d/60-goanime-retention.conf}
LOGROTATE_CONF=${LOGROTATE_CONF:-/etc/logrotate.d/goanime}
LOGROTATE=${LOGROTATE:-logrotate}
RSYSLOG_DIR=${RSYSLOG_DIR:-/etc/rsyslog.d}
RSYSLOGD=${RSYSLOGD:-rsyslogd}
CADDY_LOG=${CADDY_LOG:-/var/log/caddy/goanime.log}
STATE_DIR=${STATE_DIR:-/var/lib/goanime}
AGE_ENV_FILE=${AGE_ENV_FILE:-/root/goanime-age.env}
PROM_RULES=${PROM_RULES:-/etc/prometheus/rules/goanime.yml}
PROMTOOL=${PROMTOOL:-promtool}
# Домен сайта для Caddyfile ({$SITE_DOMAIN}). Файл без секретов, его читает systemd-unit Caddy.
SITE_DOMAIN_FILE=${SITE_DOMAIN_FILE:-/etc/caddy/site-domain.env}
CADDY_DOMAIN_DROPIN=${CADDY_DOMAIN_DROPIN:-/etc/systemd/system/caddy.service.d/site-domain.conf}
# Каталог admin-сокета Caddy (аудит 2026-11-23, С2; ADR 0071). Пусто — не ставить.
CADDY_ADMIN_DROPIN=${CADDY_ADMIN_DROPIN-/etc/systemd/system/caddy.service.d/10-admin-socket.conf}
UNIT_DIR=$(dirname "$UNIT")
WORKER_UNIT=${WORKER_UNIT:-$UNIT_DIR/goanime-media-worker.service}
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
# Состояние бэкапа для метрик (L3 O4, ADR 0028): каталог root:goanime 0750 — пишет scripts/backup.sh (root),
# читает приложение. Путь задаётся в .env: APP_BACKUP_STATUS_FILE=$STATE_DIR/backup.prom. Вне релиза.
setup_state_dir() {
  install -d -m 750 "$STATE_DIR" || { echo "предупреждение: нет каталога $STATE_DIR — метрика бэкапа не заработает" >&2; return 0; }
  if [ -n "$MEDIA_OWNER" ]; then chown "root:$MEDIA_OWNER" "$STATE_DIR" || true; fi
}
# Каталог локальной GeoIP-базы (ADR 0022): root:root 0755, файл 0644 читает goanime через ReadOnlyPaths.
setup_geoip_dir() {
  install -d -m 755 "$APP_DIR/geoip" || echo "предупреждение: нет $APP_DIR/geoip — база стран не установится" >&2
}

# Off-site копия (ADR 0028): rclone + age из пакетов, конфиг без секретов.
# Секрет S3 и открытый ключ age на сервер кладёт оператор (не из репозитория); существующие файлы не перезаписываются.
install_backup_offsite() {
  if command -v apt-get >/dev/null 2>&1; then
    if ! command -v rclone >/dev/null 2>&1 || ! command -v age >/dev/null 2>&1; then
      DEBIAN_FRONTEND=noninteractive apt-get install -y -qq rclone age </dev/null || echo "предупреждение: не установлены rclone/age — off-site копия не заработает" >&2
    fi
  fi
  install -d -m 750 /etc/goanime || { echo "предупреждение: нет /etc/goanime" >&2; return 0; }
  if [ ! -f /etc/goanime/rclone.conf ] && [ -f deploy/server/rclone.conf ]; then
    install -m 640 deploy/server/rclone.conf /etc/goanime/rclone.conf
  fi
  if [ ! -f /etc/goanime/backup-offsite.env ] && [ -f deploy/server/backup-offsite.env.example ]; then
    install -m 640 deploy/server/backup-offsite.env.example /etc/goanime/backup-offsite.env
  fi
  if [ ! -f /etc/goanime/backup-age.pub ]; then
    echo "off-site: нет /etc/goanime/backup-age.pub — положите открытый ключ age (секретный ключ на сервер не копировать)" >&2
  fi
  if [ ! -f /root/goanime-s3.env ]; then
    echo "off-site: нет /root/goanime-s3.env (0600, AWS_ACCESS_KEY_ID/AWS_SECRET_ACCESS_KEY) — выгрузка в S3 не заработает" >&2
  fi
  install -d -m 755 /var/lib/node_exporter/textfile 2>/dev/null || true
}
# Правила алертов (ADR 0028): если Prometheus установлен — проверка promtool и установка в $PROM_RULES,
# reload только при изменении. Нет Prometheus или promtool — сообщение, деплой не падает. Вне релиза.
install_alert_rules() {
  [ -f deploy/monitoring/alerts.yml ] || return 0
  if [ ! -d "$(dirname "$PROM_RULES")" ]; then
    echo "мониторинг: Prometheus не установлен (нет $(dirname "$PROM_RULES")) — правила алертов не подключены (docs/runbooks/monitoring.md)"
    return 0
  fi
  if ! command -v "$PROMTOOL" >/dev/null 2>&1; then
    echo "предупреждение: нет promtool — правила алертов не проверены и не установлены" >&2; return 0
  fi
  if ! $PROMTOOL check rules deploy/monitoring/alerts.yml >/dev/null </dev/null; then
    echo "предупреждение: deploy/monitoring/alerts.yml не прошёл promtool check rules — не установлен" >&2; return 0
  fi
  if put_conf deploy/monitoring/alerts.yml "$PROM_RULES"; then
    $SYSTEMCTL reload prometheus </dev/null || echo "предупреждение: prometheus не перезагружен (systemctl reload prometheus)" >&2
  fi
}
# Роли БД (ADR 0003, 0011): roles.sql идемпотентен, выполняется суперпользователем в контейнере БД до миграций —
# новая роль (goanime_worker) должна существовать раньше GRANT в миграции. Пароли здесь не задаются.
apply_roles() {
  [ -f scripts/db/roles.sql ] || { echo "нет scripts/db/roles.sql в релизе" >&2; return 1; }
  # shellcheck disable=SC2016 # переменные раскрываются внутри контейнера
  $COMPOSE exec -T db sh -c 'psql -X -q -v ON_ERROR_STOP=1 -U "$POSTGRES_USER" -d "$POSTGRES_DB"' < scripts/db/roles.sql
}
# media-worker (ADR 0011): системный пользователь, каталог исходников root:goanime-media 0750.
# Сервис включается, только если есть .env.worker (WORKER_DATABASE_URL); иначе — подсказка, деплой не падает.
setup_media_worker() {
  mkdir -p media/sources
  if [ -n "$MEDIA_GROUP" ]; then
    getent group "$MEDIA_GROUP" >/dev/null || groupadd --system "$MEDIA_GROUP"
    id -u "$MEDIA_GROUP" >/dev/null 2>&1 || useradd --system --gid "$MEDIA_GROUP" --no-create-home --home-dir /nonexistent --shell /usr/sbin/nologin "$MEDIA_GROUP"
    chown root:"$MEDIA_GROUP" media/sources && chmod 750 media/sources
  fi
  # Готовый HLS (ADR 0012): пишет только воркер.
  mkdir -p media/hls
  if [ -n "$MEDIA_GROUP" ]; then
    chown "$MEDIA_GROUP:$MEDIA_GROUP" media/hls && chmod 750 media/hls
  fi
  [ -f deploy/server/goanime-media-worker.service ] && install -m 644 deploy/server/goanime-media-worker.service "$WORKER_UNIT"
  command -v ffprobe >/dev/null 2>&1 && command -v ffmpeg >/dev/null 2>&1 ||
    echo "предупреждение: ffmpeg/ffprobe не установлены (apt install ffmpeg) — media-worker не запустится" >&2
}
start_media_worker() {
  [ -f "$WORKER_UNIT" ] && [ -x bin/media-worker ] || return 0
  if [ ! -f .env.worker ]; then
    echo "media-worker не включён: нет $APP_DIR/.env.worker (WORKER_DATABASE_URL) — runbook «Видео»" >&2
    return 0
  fi
  chown root:root .env.worker 2>/dev/null || true; chmod 600 .env.worker
  { $SYSTEMCTL enable goanime-media-worker >/dev/null 2>&1 </dev/null || true; }
  $SYSTEMCTL restart goanime-media-worker </dev/null || echo "предупреждение: media-worker не перезапущен (journalctl -u goanime-media-worker)" >&2
}
# Хост из URL вида https://lainlinux.ru или http://127.0.0.1:8081/path.
host_from_url() {
  local u=${1-}
  u=${u#http://}
  u=${u#https://}
  u=${u%%/*}
  u=${u%%:*}
  printf '%s' "$u"
}
# SITE_DOMAIN / APP_DOMAIN / PUBLIC_URL, иначе APP_BASE_URL из .env (только эта строка, файл целиком не подключаем).
resolve_site_domain() {
  local u host
  if [ -n "${SITE_DOMAIN:-}" ]; then host=$SITE_DOMAIN
  elif [ -n "${APP_DOMAIN:-}" ]; then host=$APP_DOMAIN
  elif [ -n "${PUBLIC_URL:-}" ]; then host=$(host_from_url "$PUBLIC_URL")
  elif [ -f .env ]; then
    u=$(awk -F= '$1=="APP_BASE_URL"{sub(/^[^=]+=/,""); gsub(/\r/,""); gsub(/^["'\'']|["'\'']$/,""); print; exit}' .env)
    host=$(host_from_url "$u")
  else
    host=
  fi
  printf '%s' "$host"
}
# Если в Caddyfile есть {$SITE_DOMAIN} — записать домен для validate/reload и для systemd.
configure_caddy_domain() {
  grep -qF '{$SITE_DOMAIN}' "$CADDYFILE" 2>/dev/null || return 0
  local host
  host=$(resolve_site_domain)
  if [ -z "$host" ] || ! printf '%s' "$host" | grep -Eq '^[A-Za-z0-9]([A-Za-z0-9.-]*[A-Za-z0-9])?$'; then
    echo "нет SITE_DOMAIN/APP_DOMAIN/PUBLIC_URL и APP_BASE_URL: в Caddyfile нужен домен ({$SITE_DOMAIN})" >&2
    return 1
  fi
  SITE_DOMAIN=$host
  export SITE_DOMAIN
  if [ -z "${PUBLIC_URL:-}" ]; then PUBLIC_URL="https://$SITE_DOMAIN"; export PUBLIC_URL; fi
  umask 022
  printf 'SITE_DOMAIN=%s\n' "$SITE_DOMAIN" > "$SITE_DOMAIN_FILE"
  chmod 644 "$SITE_DOMAIN_FILE"
  if [ -n "$CADDY_DOMAIN_DROPIN" ]; then
    install -d -m 755 "$(dirname "$CADDY_DOMAIN_DROPIN")"
    printf '[Service]\nEnvironmentFile=%s\n' "$SITE_DOMAIN_FILE" > "$CADDY_DOMAIN_DROPIN"
  fi
}
# Drop-in caddy.service с RuntimeDirectory=caddy (0750) для admin-сокета. Вне комплекта (не откатывается):
# старому Caddyfile с admin на TCP он не мешает. Первый переход TCP→сокет: reload не найдёт сокет
# (его ещё нет) — reload_caddy перейдёт к restart.
install_caddy_admin_socket() {
  [ -n "$CADDY_ADMIN_DROPIN" ] || return 0
  if put_conf deploy/server/caddy-admin-socket.conf "$CADDY_ADMIN_DROPIN"; then
    echo "Caddy: установлен $CADDY_ADMIN_DROPIN (admin API на unix-сокете) — Caddy будет перезапущен"
  fi
  return 0
}
reload_caddy() {
  if [ -f "$SITE_DOMAIN_FILE" ]; then set -a; # shellcheck disable=SC1090
    . "$SITE_DOMAIN_FILE"; set +a; fi
  $CADDY validate --config "$CADDYFILE" --adapter caddyfile >/dev/null </dev/null &&
    { $SYSTEMCTL reload caddy </dev/null || $SYSTEMCTL restart caddy </dev/null; }
}

# 1. Снимок прошлого комплекта.
snapshot .prev.new
rm -rf .prev && mv .prev.new .prev
OLD_UNIT=$(sha "$UNIT"); OLD_CADDY=$(sha "$CADDYFILE"); OLD_COMPOSE=$(sha docker-compose.yml)


# Ключ HMAC cookie age_ok (ADR 0084). Создаёт /root/goanime-age.env, если его нет; значение не печатает.
ensure_age_key() {
  local f=${AGE_ENV_FILE:-/root/goanime-age.env} tmp dir
  if [ -f "$f" ]; then
    chmod 600 "$f" 2>/dev/null || true
    { chown root:root "$f" 2>/dev/null || true; }
    return 0
  fi
  command -v openssl >/dev/null 2>&1 || { echo "нет openssl — не создать $f" >&2; return 1; }
  dir=$(dirname "$f")
  if ! mkdir -p "$dir" 2>/dev/null || [ ! -w "$dir" ]; then
    echo "предупреждение: нет $f (APP_AGE_KEY) — от root install создаст файл, значение не выводится" >&2
    return 0
  fi
  tmp=$(mktemp "$dir/goanime-age.env.XXXXXX")
  printf 'APP_AGE_KEY=%s
' "$(openssl rand -base64 32)" > "$tmp"
  chmod 600 "$tmp"
  { chown root:root "$tmp" 2>/dev/null || true; }
  mv "$tmp" "$f"
  echo "создан $f (ключ не выводится)" >&2
}

# 2. Установка нового.
for i in "${ITEMS[@]}"; do
  [ -e "$SRC/$i" ] || continue
  rm -rf "$i"; cp -a "$SRC/$i" .
  # Файлы релиза — root:root (аудит, Н5): uid сборочной машины не должен владеть бинарниками на сервере.
  if [ "$(id -u)" = 0 ]; then chown -R root:root -- "$i"; fi
done
install -m 644 deploy/server/goanime.service "$UNIT"
install -m 644 deploy/server/Caddyfile "$CADDYFILE"
configure_caddy_domain
install_caddy_admin_socket
# Обслуживание по таймеру (bin/admin cleanup + audit-purge) и каталог постеров из админки (ADR 0008).
install -m 644 deploy/server/goanime-maintenance.service deploy/server/goanime-maintenance.timer "$UNIT_DIR/"
install -m 644 deploy/server/goanime-backup.service deploy/server/goanime-backup.timer "$UNIT_DIR/"
install -m 644 deploy/server/goanime-geoip.service deploy/server/goanime-geoip.timer "$UNIT_DIR/"
install -m 644 deploy/server/goanime-restore-test.service deploy/server/goanime-restore-test.timer "$UNIT_DIR/"
install_backup_offsite
# Обёртка таймера — вне релиза (не откатывается): пропускает команды, которых нет в bin/admin.
install -D -m 755 deploy/server/maintenance.sh "$MAINT_BIN"
install_log_retention
setup_state_dir
setup_geoip_dir
install_alert_rules
mkdir -p media/uploads/posters media/uploads/avatars media/uploads/frames
if [ -n "$MEDIA_OWNER" ]; then
  chown "$MEDIA_OWNER:$MEDIA_OWNER" media/uploads media/uploads/posters media/uploads/avatars media/uploads/frames && chmod 750 media/uploads media/uploads/posters media/uploads/avatars media/uploads/frames
fi
setup_media_worker
snapshot .current.new && rm -rf .current && mv .current.new .current  # манифест установленного комплекта
ok=1
# Цепочка через && (set -e внутри списков с || не действует).
$SYSTEMCTL daemon-reload </dev/null &&
  $COMPOSE up -d --wait db </dev/null &&
  { chown root:root .env 2>/dev/null || true; } && chmod 600 .env &&  # приложению файл не нужен: переменные даёт systemd
  { test -f .env.migrate || { echo "нет $APP_DIR/.env.migrate (MIGRATE_DATABASE_URL)" >&2; false; }; } &&
  apply_roles &&
  ( set -a; . ./.env; . ./.env.migrate; set +a; $MIGRATE up ) </dev/null &&
  { convert_posters || echo "предупреждение: постеры не переведены в WebP (старые .jpg продолжают отдаваться)" >&2; } &&
  ensure_age_key &&
  { $SYSTEMCTL enable goanime >/dev/null 2>&1 </dev/null || true; } &&
  $SYSTEMCTL restart goanime </dev/null &&
  { $SYSTEMCTL enable --now goanime-maintenance.timer >/dev/null 2>&1 </dev/null || echo "предупреждение: таймер обслуживания не включён" >&2; } &&
  { $SYSTEMCTL enable --now goanime-backup.timer >/dev/null 2>&1 </dev/null || echo "предупреждение: таймер бэкапа не включён" >&2; } &&
  { $SYSTEMCTL enable --now goanime-geoip.timer >/dev/null 2>&1 </dev/null || echo "предупреждение: таймер GeoIP не включён" >&2; } &&
  { $SYSTEMCTL enable --now goanime-restore-test.timer >/dev/null 2>&1 </dev/null || echo "предупреждение: таймер restore-test не включён" >&2; } &&
  start_media_worker &&
  reload_caddy || ok=0

# 3. Решающие проверки на сервере: loopback (провал → откат), затем HTTPS через Caddy.
if [ "$ok" = 1 ] && bash "$SMOKE" "$LOCAL_URL" </dev/null; then
  if SMOKE_READY_TIMEOUT=30 SMOKE_RETRIES=3 bash "$SMOKE" "$PUBLIC_URL" </dev/null; then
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
# media-worker: unit вне комплекта; в прошлом релизе может не быть bin/media-worker — тогда сервис останавливается.
if [ -f "$WORKER_UNIT" ] && [ -f .env.worker ]; then
  if [ -x bin/media-worker ]; then $SYSTEMCTL restart goanime-media-worker </dev/null || true
  else $SYSTEMCTL stop goanime-media-worker </dev/null || true; fi
fi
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
if [ "$rc" = 0 ] && bash "$SMOKE" "$LOCAL_URL" </dev/null; then
  echo "откат выполнен, прошлый релиз отвечает" >&2
else
  echo "откат выполнен с ошибками или прошлый релиз не прошёл проверку — нужна ручная починка" >&2
fi
exit 1
