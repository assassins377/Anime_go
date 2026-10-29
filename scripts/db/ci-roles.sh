#!/usr/bin/env bash
# CI: роли со случайными паролями на каждый запуск; DSN передаются следующим шагам через GITHUB_ENV.
set -euo pipefail
cd "$(dirname "$0")"
mp=$(openssl rand -hex 16)
ap=$(openssl rand -hex 16)
echo "::add-mask::$mp"
echo "::add-mask::$ap"
MIGRATOR_DB_PASSWORD=$mp APP_DB_PASSWORD=$ap ./setup-roles.sh
base="host=127.0.0.1 port=5433 dbname=goanime sslmode=disable"
{
  echo "MIGRATE_DATABASE_URL=$base user=goanime_migrator password=$mp"
  echo "APP_DATABASE_URL=$base user=goanime_app password=$ap"
} >> "$GITHUB_ENV"
