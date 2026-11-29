#!/usr/bin/env bash
# Проверка готовности после деплоя: ждёт /readyz, затем короткий smoke основных страниц.
#   scripts/smoke.sh [BASE_URL]        (по умолчанию http://127.0.0.1:8081)
# Окружение: SMOKE_READY_TIMEOUT (с, по умолчанию 30), SMOKE_SLUG (frieren), SMOKE_Q (поисковая строка),
#   SMOKE_RETRIES (попыток на страницу, по умолчанию 1), SMOKE_MAX_TIME (таймаут запроса, с, по умолчанию 10).
#   SMOKE_SKIP_TITLE=1 — не проверять /anime/$SLUG (чистый сервер без каталога).
# Запросов немного (≈7), лимит частоты списков (burst 20) не задевается.
# Код выхода: 0 — всё в порядке; 1 — /readyz не стал 200 за таймаут; 2 — провалилась страница.
set -euo pipefail
BASE=${1:-http://127.0.0.1:8081}
BASE=${BASE%/}
TIMEOUT=${SMOKE_READY_TIMEOUT:-30}
RETRIES=${SMOKE_RETRIES:-1}
MAXT=${SMOKE_MAX_TIME:-10}
SLUG=${SMOKE_SLUG:-frieren}
Q=${SMOKE_Q:-%D0%B2%D0%BE%D0%B6} # «вож»
TMP=$(mktemp)
JAR=$(mktemp)
trap 'rm -f "$TMP" "$JAR"' EXIT
# shellcheck source=lib-age-confirm.sh disable=SC1091
. "$(dirname "$0")/lib-age-confirm.sh"

deadline=$((SECONDS + TIMEOUT))
code=000
while :; do
  code=$(curl -s -o "$TMP" -w '%{http_code}' --max-time "$MAXT" "$BASE/readyz" || true)
  [ "$code" = 200 ] && break
  if [ "$SECONDS" -ge "$deadline" ]; then
    echo "smoke: FAIL /readyz = $code через ${TIMEOUT}s ($BASE): $(head -c 200 "$TMP" 2>/dev/null)" >&2
    exit 1
  fi
  sleep 1
done
echo "smoke: /readyz 200"
if ! age_confirm "$BASE" "$JAR"; then
  echo "smoke: FAIL не удалось подтвердить возраст на $BASE/age" >&2
  exit 2
fi

fail=0
# путь | ожидаемый код | маркер в теле
check() {
  local path=$1 want=$2 marker=$3 got err i
  for ((i = 1; i <= RETRIES; i++)); do
    got=$(curl -s -o "$TMP" -w '%{http_code}' --max-time "$MAXT" -b "$JAR" "$BASE$path" || true)
    if [ "$got" != "$want" ]; then
      err="код $got, ожидался $want"
    elif ! grep -qF -- "$marker" "$TMP"; then
      err="нет маркера «$marker»"
    else
      echo "smoke: ok $path ($got)"; return
    fi
    [ "$i" -lt "$RETRIES" ] && { echo "smoke: повтор $path ($err), попытка $((i + 1))/$RETRIES" >&2; sleep 1; }
  done
  echo "smoke: FAIL $path: $err" >&2; fail=1
}
check / 200 '<title>Главная — Hentaiplus'
if [ "${SMOKE_SKIP_TITLE:-0}" = 1 ]; then
  # Пустой каталог (контент не загружен): шаблон пишет «Ничего не найдено.», без «Найдено: N».
  check /catalog 200 'Ничего не найдено.'
  check "/search?q=$Q" 200 'Ничего не найдено.'
  echo "smoke: пропуск /anime/$SLUG (SMOKE_SKIP_TITLE=1)"
else
  check /catalog 200 'Найдено: '
  check "/search?q=$Q" 200 'Найдено: '
  check "/anime/$SLUG" 200 '<h1'
fi
check /help 200 '<h1>Помощь</h1>'
check /anime/no-such-title-smoke 404 'Страница не найдена'
# CSS — по ссылке из главной (с хэшем версии).
css=$(curl -s --max-time "$MAXT" --retry "$((RETRIES - 1))" -b "$JAR" "$BASE/" | grep -o 'href="/static/app\.css[^"]*"' | head -n1 | cut -d'"' -f2 || true)
if [ -z "$css" ]; then
  echo "smoke: FAIL нет ссылки на /static/app.css на главной" >&2; fail=1
else
  check "$css" 200 '{'
fi
if [ "$fail" -ne 0 ]; then
  exit 2
fi
echo "smoke: OK $BASE"
