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
cp scripts/backup.sh "$STAGE/scripts/"
cp -r scripts/db "$STAGE/scripts/"
tar czf "$STAGE/release.tgz" -C "$STAGE" bin web config docker-compose.yml scripts deploy
scp -q "$STAGE/release.tgz" "$HOST":/tmp/goanime-release.tgz
ssh "$HOST" 'set -e
cd /opt/anime_go
tar xzf /tmp/goanime-release.tgz && rm /tmp/goanime-release.tgz
install -m 644 deploy/server/goanime.service /etc/systemd/system/goanime.service
install -m 644 deploy/server/Caddyfile /etc/caddy/Caddyfile
systemctl daemon-reload
docker compose up -d --wait db
test -f .env.migrate || { echo "нет /opt/anime_go/.env.migrate (MIGRATE_DATABASE_URL): docs/runbooks/deploy-test-server.md" >&2; exit 1; }
( set -a; . ./.env; . ./.env.migrate; set +a; ./bin/migrate up )
systemctl enable goanime >/dev/null 2>&1; systemctl restart goanime
systemctl reload caddy || systemctl restart caddy
sleep 1; systemctl is-active goanime'
echo "готово: https://hentaiplus.com.ru/"
