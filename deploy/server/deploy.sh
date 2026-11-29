#!/usr/bin/env bash
# Сборка локально и выкладка на тестовый сервер. Использование: deploy/server/deploy.sh [ssh-хост] (по умолчанию iron-179)
# Первичная настройка сервера (swap, ufw, docker, caddy, .env) — см. docs/runbooks/deploy-test-server.md.
# SMOKE_SLUG=slug SMOKE_Q=строка — что проверять на сервере (каталог без frieren). SMOKE_SKIP_TITLE=1 — не проверять /anime/frieren (чистый сервер без каталога).
set -euo pipefail
cd "$(dirname "$0")/../.."
HOST=${1:-iron-179}
make generate css >/dev/null
# Сборка во временном каталоге вне общей папки (hgfs меняет mtime во время чтения tar).
STAGE=$(mktemp -d); trap 'rm -rf "$STAGE"' EXIT
mkdir -p "$STAGE/bin" "$STAGE/scripts"
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags='-s -w' -o "$STAGE/bin/web" ./cmd/web
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags='-s -w' -o "$STAGE/bin/migrate" ./cmd/migrate
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags='-s -w' -o "$STAGE/bin/admin" ./cmd/admin
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags='-s -w' -o "$STAGE/bin/media-worker" ./cmd/media-worker
cp -r --parents web/static config docker-compose.yml deploy/server deploy/monitoring "$STAGE"/
cp scripts/backup.sh scripts/smoke.sh scripts/restore-test.sh scripts/run-restore-test.sh scripts/update-geoip.sh scripts/lib-age-confirm.sh "$STAGE/scripts/"
cp -r scripts/db "$STAGE/scripts/"
# RELEASE — коммит (с пометкой -dirty при незакоммиченных изменениях), попадает в манифест.
{ git rev-parse HEAD; git diff --quiet HEAD -- || echo dirty; } 2>/dev/null | paste -sd- > "$STAGE/RELEASE" || echo unknown > "$STAGE/RELEASE"
# Владелец в архиве — root:root (аудит 2026-11-23, Н5): иначе tar от root на сервере сохранил бы uid сборщика.
tar czf "$STAGE/release.tgz" --owner=0 --group=0 --numeric-owner -C "$STAGE" bin web config docker-compose.yml scripts deploy RELEASE
# Медленный канал рвёт соединение: докачка rsync --partial, до UPLOAD_TRIES попыток, затем сверка sha256.
sum=$(sha256sum "$STAGE/release.tgz" | cut -d' ' -f1)
ok=0
for i in $(seq 1 "${UPLOAD_TRIES:-10}"); do
  if rsync -q --partial --inplace --timeout=60 "$STAGE/release.tgz" "$HOST":/tmp/goanime-release.tgz &&
     [ "$(ssh "$HOST" sha256sum /tmp/goanime-release.tgz | cut -d' ' -f1)" = "$sum" ]; then ok=1; break; fi
  echo "выгрузка: попытка $i не удалась, повтор" >&2; sleep 5
done
[ "$ok" = 1 ] || { echo "ДЕПЛОЙ ПРОВАЛЕН: не удалось выгрузить релиз" >&2; exit 1; }
# PUBLIC_URL — внешний HTTPS. Пусто: install.sh возьмёт хост из APP_BASE_URL на сервере.
PUBLIC_URL=${PUBLIC_URL:-}
# Установка и полный откат комплекта — deploy/server/install.sh на сервере.
# NO_ROLLBACK=1 — не откатывать автоматически при провале проверки.
# shellcheck disable=SC2029 # NO_ROLLBACK и PUBLIC_URL намеренно раскрываются локально
# SMOKE_SLUG/SMOKE_Q — тайтл и поисковая строка для smoke на сервере (по умолчанию frieren / «вож»).
# printf %q — значения попадают в удалённую команду как один аргумент.
ssh "$HOST" "NO_ROLLBACK=${NO_ROLLBACK:-0} PUBLIC_URL=$PUBLIC_URL SMOKE_SKIP_TITLE=${SMOKE_SKIP_TITLE:-0} SMOKE_SLUG=$(printf %q "${SMOKE_SLUG:-frieren}") SMOKE_Q=$(printf %q "${SMOKE_Q:-%D0%B2%D0%BE%D0%B6}")" 'bash -s' <<'REMOTE'
set -euo pipefail
R=$(mktemp -d /tmp/goanime-release.XXXXXX)
trap 'rm -rf "$R" /tmp/goanime-release.tgz' EXIT
tar xzf /tmp/goanime-release.tgz --no-same-owner -C "$R"
bash "$R/deploy/server/install.sh" "$R"
REMOTE
# Снаружи с машины деплоя — только предупреждение: канал до сервера бывает медленным,
# решающие проверки уже прошли на сервере. STRICT_REMOTE_SMOKE=1 — сделать её обязательной.
if [ -z "$PUBLIC_URL" ]; then
  echo "готово (PUBLIC_URL не задан: внешний smoke с машины деплоя пропущен; на сервере проверки пройдены)"
  exit 0
fi
if ! SMOKE_READY_TIMEOUT=60 SMOKE_RETRIES=3 SMOKE_MAX_TIME=30 scripts/smoke.sh "$PUBLIC_URL"; then
  if [ "${STRICT_REMOTE_SMOKE:-0}" = 1 ]; then
    echo "ДЕПЛОЙ ПРОВАЛЕН: с машины деплоя $PUBLIC_URL не отвечает (STRICT_REMOTE_SMOKE=1)" >&2
    exit 1
  fi
  echo "ПРЕДУПРЕЖДЕНИЕ: с машины деплоя $PUBLIC_URL отвечает не полностью (медленный канал?); на сервере проверки пройдены" >&2
fi
echo "готово: $PUBLIC_URL/"
