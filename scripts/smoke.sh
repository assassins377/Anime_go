#!/usr/bin/env bash
# Проверка готовности после деплоя: ждёт /readyz, затем короткий smoke основных страниц.
#   scripts/smoke.sh [BASE_URL]        (по умолчанию http://127.0.0.1:8081)
# Окружение: SMOKE_READY_TIMEOUT (с, по умолчанию 30), SMOKE_SLUG (frieren), SMOKE_Q (поисковая строка).
# Запросов немного (≈7), лимит частоты списков (burst 20) не задевается.
# Код выхода: 0 — всё в порядке; 1 — /readyz не стал 200 за таймаут; 2 — провалилась страница.
set -euo pipefail
BASE=${1:-http://127.0.0.1:8081}
BASE=${BASE%/}
TIMEOUT=${SMOKE_READY_TIMEOUT:-30}
SLUG=${SMOKE_SLUG:-frieren}
Q=${SMOKE_Q:-%D0%B2%D0%BE%D0%B6} # «вож»
COOKIE=age_ok=v1                  # барьер 18+ (ADR 0001), иначе 303 на /age
TMP=$(mktemp)
trap 'rm -f "$TMP"' EXIT

deadline=$((SECONDS + TIMEOUT))
code=000
while :; do
  code=$(curl -s -o "$TMP" -w '%{http_code}' --max-time 5 "$BASE/readyz" || true)
  [ "$code" = 200 ] && break
  if [ "$SECONDS" -ge "$deadline" ]; then
    echo "smoke: FAIL /readyz = $code через ${TIMEOUT}s ($BASE): $(head -c 200 "$TMP" 2>/dev/null)" >&2
    exit 1
  fi
  sleep 1
done
echo "smoke: /readyz 200"

fail=0
# путь | ожидаемый код | маркер в теле
check() {
  local path=$1 want=$2 marker=$3 got
  got=$(curl -s -o "$TMP" -w '%{http_code}' --max-time 10 -b "$COOKIE" "$BASE$path" || true)
  if [ "$got" != "$want" ]; then
    echo "smoke: FAIL $path: код $got, ожидался $want" >&2; fail=1; return
  fi
  if ! grep -qF -- "$marker" "$TMP"; then
    echo "smoke: FAIL $path: нет маркера «$marker»" >&2; fail=1; return
  fi
  echo "smoke: ok $path ($got)"
}
check / 200 '<title>Главная — Hentaiplus'
check /catalog 200 'Найдено: '
check "/search?q=$Q" 200 'Найдено: '
check "/anime/$SLUG" 200 '<h1'
check /help 200 '<h1>Помощь</h1>'
check /anime/no-such-title-smoke 404 'Страница не найдена'
# CSS — по ссылке из главной (с хэшем версии).
css=$(curl -s --max-time 10 -b "$COOKIE" "$BASE/" | grep -o 'href="/static/app\.css[^"]*"' | head -n1 | cut -d'"' -f2 || true)
if [ -z "$css" ]; then
  echo "smoke: FAIL нет ссылки на /static/app.css на главной" >&2; fail=1
else
  check "$css" 200 '{'
fi
if [ "$fail" -ne 0 ]; then
  exit 2
fi
echo "smoke: OK $BASE"
