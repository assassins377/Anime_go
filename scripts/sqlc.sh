#!/usr/bin/env bash
# sqlc v1.30.0: локальный бинарник, если версия совпадает, иначе docker-образ sqlc/sqlc:1.30.0.
set -euo pipefail
cd "$(dirname "$0")/.."
VER=1.30.0
if command -v sqlc >/dev/null && [ "$(sqlc version)" = "v$VER" ]; then exec sqlc "$@"; fi
exec docker run --rm -u "$(id -u):$(id -g)" -v "$PWD:/src" -w /src "sqlc/sqlc:$VER" "$@"
