#!/usr/bin/env bash
# CI: роли со случайными паролями на каждый запуск; DSN передаются следующим шагам через GITHUB_ENV.
set -euo pipefail
cd "$(dirname "$0")"
mp=$(openssl rand -hex 16)
ap=$(openssl rand -hex 16)
wp=$(openssl rand -hex 16)
echo "::add-mask::$mp"
echo "::add-mask::$ap"
echo "::add-mask::$wp"
MIGRATOR_DB_PASSWORD=$mp APP_DB_PASSWORD=$ap WORKER_DB_PASSWORD=$wp ./setup-roles.sh
base="host=127.0.0.1 port=5433 dbname=goanime sslmode=disable"
{
  echo "MIGRATE_DATABASE_URL=$base user=goanime_migrator password=$mp"
  echo "APP_DATABASE_URL=$base user=goanime_app password=$ap"
  echo "WORKER_DATABASE_URL=$base user=goanime_worker password=$wp"
} >> "$GITHUB_ENV"
