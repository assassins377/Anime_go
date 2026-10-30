#!/usr/bin/env bash
# Сборка локально и выкладка на тестовый сервер. Использование: deploy/server/deploy.sh [ssh-хост] (по умолчанию iron-179)
# Первичная настройка сервера (swap, ufw, docker, caddy, .env) — см. docs/runbooks/deploy-test-server.md.
set -euo pipefail
cd "$(dirname "$0")/../.."
HOST=${1:-iron-179}
make generate css >/dev/null
# Сборка во временном каталоге вне общей папки (hgfs меняет mtime во время чтения tar).
STAGE=$(mktemp -d); trap 'rm -rf "$STAGE"' EXIT
mkdir -p "$STAGE/bin" "$STAGE/scripts"
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags='-s -w' -o "$STAGE/bin/web" ./cmd/web
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags='-s -w' -o "$STAGE/bin/migrate" ./cmd/migrate
cp -r --parents web/static config docker-compose.yml deploy/server "$STAGE"/
cp scripts/backup.sh scripts/smoke.sh "$STAGE/scripts/"
cp -r scripts/db "$STAGE/scripts/"
tar czf "$STAGE/release.tgz" -C "$STAGE" bin web config docker-compose.yml scripts deploy
scp -q "$STAGE/release.tgz" "$HOST":/tmp/goanime-release.tgz
# Удалённая часть читается bash из stdin (heredoc), поэтому у команд внутри stdin = /dev/null.
# Удалённая часть: прошлый релиз (bin, web, config, scripts) — в .prev/ для отката.
# NO_ROLLBACK=1 — не откатывать автоматически при провале проверки.
# shellcheck disable=SC2029 # NO_ROLLBACK намеренно раскрывается локально
ssh "$HOST" "NO_ROLLBACK=${NO_ROLLBACK:-0}" 'bash -s' <<'REMOTE'
set -euo pipefail
cd /opt/anime_go
rm -rf .prev.new && mkdir .prev.new
for d in bin web config scripts; do [ -e "$d" ] && cp -a "$d" .prev.new/; done
rm -rf .prev && mv .prev.new .prev
tar xzf /tmp/goanime-release.tgz && rm /tmp/goanime-release.tgz
install -m 644 deploy/server/goanime.service /etc/systemd/system/goanime.service
install -m 644 deploy/server/Caddyfile /etc/caddy/Caddyfile
systemctl daemon-reload
docker compose up -d --wait db </dev/null
chown root:root .env && chmod 600 .env  # приложение получает переменные от systemd, файл ему не нужен
test -f .env.migrate || { echo "нет /opt/anime_go/.env.migrate (MIGRATE_DATABASE_URL): docs/runbooks/deploy-test-server.md" >&2; exit 1; }
( set -a; . ./.env; . ./.env.migrate; set +a; ./bin/migrate up ) </dev/null
systemctl enable goanime >/dev/null 2>&1 </dev/null; systemctl restart goanime </dev/null
systemctl reload caddy </dev/null || systemctl restart caddy </dev/null
# Готовность: /readyz (с БД) и smoke основных страниц напрямую на 127.0.0.1:8081.
if scripts/smoke.sh http://127.0.0.1:8081 </dev/null; then
  exit 0
fi
echo "ДЕПЛОЙ ПРОВАЛЕН: приложение не прошло проверку готовности. Последние строки журнала:" >&2
journalctl -u goanime -n 30 --no-pager -o cat >&2 </dev/null || true
if [ "$NO_ROLLBACK" = 1 ] || [ ! -x .prev/bin/web ]; then
  echo "откат не выполнялся (NO_ROLLBACK=1 или нет .prev/)" >&2
  exit 1
fi
echo "ОТКАТ: возвращаю прошлый релиз из .prev/ (миграции БД не откатываются: forward-only)" >&2
for d in bin web config scripts; do
  [ -e ".prev/$d" ] && { rm -rf "$d"; cp -a ".prev/$d" .; }
done
systemctl restart goanime </dev/null
if [ -x scripts/smoke.sh ] && scripts/smoke.sh http://127.0.0.1:8081 </dev/null; then
  echo "откат выполнен, прошлый релиз отвечает" >&2
else
  echo "откат выполнен, но прошлый релиз тоже не прошёл проверку — нужна ручная починка" >&2
fi
exit 1
REMOTE
# Снаружи через Caddy и HTTPS (несколько запросов, лимит не задевается).
SMOKE_READY_TIMEOUT=15 scripts/smoke.sh "${PUBLIC_URL:-https://hentaiplus.com.ru}" || {
  echo "ДЕПЛОЙ ПРОВАЛЕН: приложение отвечает на сервере, но не снаружи (Caddy/HTTPS/DNS): journalctl -u caddy" >&2
  exit 1
}
echo "готово: ${PUBLIC_URL:-https://hentaiplus.com.ru}/"
