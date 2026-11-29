#!/usr/bin/env bash
# shellcheck shell=bash
# Подтверждение возрастного барьера для служебных проверок (smoke, restore-test, hardening).
# Не подключать интерактивно. Значение cookie в stdout не выводит.
# age_confirm BASE JAR — GET /age, POST с CSRF, cookie в JAR (формат curl).
age_confirm() {
  local base=${1%/} jar=$2
  local html tok maxt
  maxt=${SMOKE_MAX_TIME:-10}
  html=$(curl -sS -c "$jar" -b "$jar" --max-time "$maxt" "$base/age") || return 1
  tok=$(printf '%s' "$html" | sed -n 's/.*name="_csrf" value="\([^"]*\)".*/\1/p' | head -1)
  [ -n "$tok" ] || return 1
  curl -sS -c "$jar" -b "$jar" --max-time "$maxt" -o /dev/null \
    -X POST "$base/age" \
    -H 'Content-Type: application/x-www-form-urlencoded' \
    --data-urlencode "confirm=yes" --data-urlencode "next=/" --data-urlencode "_csrf=$tok" || return 1
  grep -q $'[[:space:]]age_ok[[:space:]]' "$jar" 2>/dev/null
}
