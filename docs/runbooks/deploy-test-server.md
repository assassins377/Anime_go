# Тестовый сервер: hentaiplus.com.ru (179.66.186.169)

SSH: `ssh iron-179` (root, ключ `~/.ssh/iron_179`; вход по паролю выключен).
ОС Ubuntu 26.04, 1 CPU, 2 ГБ RAM + swap 2 ГБ (`/swapfile`), ufw: открыты 22, 80, 443.

## Что где
- `/opt/anime_go` — релиз: `bin/web`, `bin/migrate`, `web/static`, `config`, `docker-compose.yml`, `scripts/backup.sh`.
- `/opt/anime_go/.env` — секреты (root:goanime, 640). Не коммитить. APP_ENV=production, APP_BASE_URL=https://hentaiplus.com.ru, APP_HSTS=true.
- PostgreSQL 17 — docker compose (`anime_go-db-1`), порт только `127.0.0.1:5433`, том `anime_go_pgdata`.
- Приложение — systemd `goanime.service` (пользователь `goanime`, 127.0.0.1:8081, Restart=always).
- Caddy (apt) — `/etc/caddy/Caddyfile` из `deploy/server/Caddyfile`: HTTPS Let's Encrypt, www → apex, HTTP → HTTPS. Лог `/var/log/caddy/goanime.log`.
- Бэкап — `/etc/cron.d/goanime-backup`, ежедневно 03:30 (время сервера), `BACKUP_KEEP=7`, в `/opt/anime_go/backups`, лог `/var/log/goanime-backup.log`.

## Обновление
`deploy/server/deploy.sh` (с машины разработчика): собирает linux/amd64 бинарники, отправляет архив (~10 МБ), ставит unit и Caddyfile, поднимает БД, `migrate up`, перезапускает сервис.

## Проверка готовности (автоматически в deploy.sh)
Решающие проверки — на сервере (`deploy/server/install.sh`): `scripts/smoke.sh http://127.0.0.1:8081` (провал → полный откат комплекта), затем `scripts/smoke.sh $PUBLIC_URL` с сервера через Caddy/HTTPS (3 попытки на страницу; провал → exit 1; откат, только если в релизе менялся Caddyfile). Проверка с машины деплоя (60 с на /readyz, 3 попытки, 30 с на запрос) — только ПРЕДУПРЕЖДЕНИЕ; `STRICT_REMOTE_SMOKE=1` делает её обязательной.

После рестарта `deploy.sh` на сервере запускает `scripts/smoke.sh http://127.0.0.1:8081`: ждёт `/readyz` = 200 до 30 с (`SMOKE_READY_TIMEOUT`), затем проверяет код и маркер в теле у `/`, `/catalog`, `/search?q=вож`, `/anime/frieren` (`SMOKE_SLUG`), `/help`, 404 для несуществующего тайтла и CSS по ссылке с главной (≈8 запросов — лимит частоты, burst 20, не задевается). Затем тот же smoke снаружи через Caddy (`PUBLIC_URL`, по умолчанию https://hentaiplus.com.ru).
- Провал на сервере: причина, 30 последних строк `journalctl -u goanime`, **автооткат всего комплекта** из `/opt/anime_go/.prev/`, сверка файлов с `.prev/MANIFEST`, повторный smoke, выход с кодом 1. `NO_ROLLBACK=1 deploy/server/deploy.sh` — без автоотката.

### Релиз — единый комплект (версионируется)
| Что | Где на сервере | При откате |
|---|---|---|
| `bin/`, `web/`, `config/`, `scripts/`, `deploy/`, `RELEASE` (коммит) | `/opt/anime_go/` | восстанавливается |
| `docker-compose.yml` | `/opt/anime_go/` | восстанавливается; если менялся — `docker compose up -d --wait db` (без `down`/`-v`, том `pgdata` сохраняется) |
| systemd unit | `/etc/systemd/system/goanime.service` | восстанавливается; если менялся — `systemctl daemon-reload` |
| Caddyfile | `/etc/caddy/Caddyfile` | восстанавливается; если менялся — `caddy validate` + `systemctl reload caddy` |

Перед установкой всё это копируется в `.prev/{app,infra}` с `.prev/MANIFEST` (коммит прошлого релиза, sha256 каждого файла); установленный релиз описан в `.current/MANIFEST`. После отката `install.sh` сверяет файлы с `.prev/MANIFEST`.

### Не версионируется (неизменяемая инфраструктура и данные)
`.env`, `.env.migrate`, `backups/`, `media/`, тома docker (`pgdata`), сам docker/Caddy/systemd, cron бэкапа. Миграции БД — только вперёд: откат релиза их не отменяет, несовместимая миграция требует ручной починки (бэкап, backup-restore.md).
- Провал снаружи при успехе на сервере: проблема в Caddy/HTTPS/DNS, выход 1, отката нет.
- Вручную: `ssh iron-179 /opt/anime_go/scripts/smoke.sh` или `scripts/smoke.sh https://hentaiplus.com.ru`. Коды: 1 — не готов `/readyz`, 2 — провалилась страница.

## Проверка
`curl -I https://hentaiplus.com.ru/` → 303 на `/age`; `/readyz` → 200.
Логи: `journalctl -u goanime -f`, `journalctl -u caddy`.

## Первичная настройка (уже сделана)
swap 2 ГБ; `ufw allow 22,80,443/tcp && ufw enable`; `apt install docker.io docker-compose-v2 caddy`;
`useradd -r goanime`; `.env` со случайным паролем (`openssl rand -hex 24`); deploy.sh. Seed: `bin/migrate seed` при `APP_ENV=production` запрещён без исключений (как и `reset`); данные переносятся восстановлением дампа (backup-restore.md). Откат одной миграции на сервере: `bin/migrate --force --confirm-env=production --confirm-db=<имя БД из MIGRATE_DATABASE_URL> down` (только под `.env.migrate`, перед этим бэкап).

## Постеры (только тестовый сервер)
`/opt/anime_go/media/posters/<slug>.webp` — обложки с AniList (поиск по idMal, проверка года), webp шириной 480.
Скачать/обновить: `scp deploy/server/fetch-posters.sh iron-179:/tmp/ && ssh iron-179 bash /tmp/fetch-posters.sh && ssh iron-179 systemctl restart goanime`.
Приложение читает список при старте (`APP_POSTERS_DIR`); нет файла — SVG-заглушка. Отдаёт **приложение** за возрастным барьером (`/media/posters/*`, `Cache-Control: private`, `Vary: Cookie`); без cookie `age_ok`: картинка/curl → 403, переход в браузере → 303 `/age`. Caddy файлы с диска не раздаёт (R12, ADR 0001). Файлы должны быть читаемы пользователем `goanime`. В git не хранятся.
Проверка: `curl -so /dev/null -w '%{http_code}' https://hentaiplus.com.ru/media/posters/frieren.webp` → 403; с `-b age_ok=v1` → 200 `image/webp`.

## Роли БД (ADR 0003): переход существующего сервера — выполнено, проверено 2026-10-30
Сейчас (до перехода) приложение ходит в БД суперпользователем из `.env` (`DATABASE_URL`). Новый релиз читает
`APP_DATABASE_URL`, `cmd/migrate` — `MIGRATE_DATABASE_URL`; `deploy.sh` без `/opt/anime_go/.env.migrate` останавливается
до перезапуска сервиса, так что старый релиз продолжает работать. Шаги (с машины разработчика и на сервере под root):

1. Бэкап: `ssh iron-179 'cd /opt/anime_go && scripts/backup.sh'`.
2. Скрипты ролей на сервер: `scp -r scripts/db iron-179:/opt/anime_go/scripts/`.
3. На сервере — роли и пароли (пароли не печатаются и не попадают в argv):
   ```bash
   cd /opt/anime_go && set -a && . ./.env && set +a
   umask 077
   MP=$(openssl rand -hex 24); AP=$(openssl rand -hex 24)
   docker compose exec -T db psql -X -v ON_ERROR_STOP=1 -U "$POSTGRES_USER" -d "$POSTGRES_DB" < scripts/db/roles.sql
   docker compose exec -T -e MP="$MP" -e AP="$AP" db psql -X -v ON_ERROR_STOP=1 -U "$POSTGRES_USER" -d "$POSTGRES_DB" <<'SQL'
   \getenv mp MP
   \getenv ap AP
   SET password_encryption = 'scram-sha-256';
   ALTER ROLE goanime_migrator PASSWORD :'mp';
   ALTER ROLE goanime_app PASSWORD :'ap';
   SQL
   ```
   `roles.sql` идемпотентен и передаёт `goanime_migrator` владение схемой `public`, таблицами (включая `goose_db_version`), типами.
4. Там же — раздельные DSN:
   ```bash
   printf 'MIGRATE_DATABASE_URL=postgres://goanime_migrator:%s@127.0.0.1:5433/%s?sslmode=disable\n' "$MP" "$POSTGRES_DB" > .env.migrate
   chown root:root .env.migrate && chmod 600 .env.migrate
   sed -i '/^DATABASE_URL=/d;/^APP_DATABASE_URL=/d' .env
   printf 'APP_DATABASE_URL=postgres://goanime_app:%s@127.0.0.1:5433/%s?sslmode=disable\n' "$AP" "$POSTGRES_DB" >> .env
   unset MP AP
   ```
   В `.env` (читает сервис) остаётся только пароль `goanime_app`; пароль суперпользователя `POSTGRES_PASSWORD` в нём нужен docker compose — вынести его в отдельный файл можно следующим шагом.
5. Выкладка: `deploy/server/deploy.sh` — копирует `scripts/db`, пересоздаёт контейнер БД (новые тома-монтирования, данные в томе сохраняются), применяет миграцию 00006 (GRANT SELECT) под `goanime_migrator`, перезапускает сервис. Сервис вне dev не стартует под ролью шире `goanime_app`.
6. Проверка:
   ```bash
   ssh iron-179 'cd /opt/anime_go && set -a && . ./.env && set +a && docker compose exec -T db psql -X -U "$POSTGRES_USER" -d "$POSTGRES_DB" < scripts/db/inspect-privileges.sql'
   curl -s -o /dev/null -w '%{http_code}\n' https://hentaiplus.com.ru/readyz   # 200
   ssh iron-179 journalctl -u goanime -n 50 --no-pager                          # нет ошибок dbrole
   ```
   Ожидание: `goanime_app` — все атрибуты false, `app_create=f`, `public_create=f`, на 7 таблиц только `sel=t`, `goose_db_version` и последовательности — всё `f`; владелец всех объектов — `goanime_migrator`; функций с EXECUTE для PUBLIC нет.
7. Откат: вернуть предыдущий релиз (`bin/web` старой версии читает `DATABASE_URL`) и строку `DATABASE_URL` в `.env`; роли и гранты старому релизу не мешают.

### Проверено на сервере 2026-10-30 (релиз bd7204b)
- Бэкап перед проверкой: `backups/goanime-20261030T052914Z.dump`; `roles.sql` повторно — без ошибок (идемпотентен).
- Приложение: `APP_DATABASE_URL` → `goanime_app`; в `pg_stat_activity` соединения сервиса только `goanime_app`; URL мигратора/суперпользователя в `.env` нет.
- `goanime_app`: super/createdb/createrole/replication/bypassrls = f, `rolconnlimit=50`, `statement_timeout=5s`, `idle_in_transaction_session_timeout=10s`; только SELECT на 7 таблиц; `goose_db_version` и 5 последовательностей — всё f; `app_create=f`, `public_create=f`; в ACL базы и схемы нет PUBLIC.
- Под `goanime_app`: INSERT/UPDATE/DELETE/TRUNCATE — permission denied; DROP — must be owner; CREATE TABLE — permission denied for schema public; `nextval` — denied; `migrate down` — отказ (рантайм-роль).
- Владелец схемы и всех объектов — `goanime_migrator`; `bin/migrate status` под `.env.migrate` — версия 6; `bin/migrate --force --confirm-env=… --confirm-db=… reset` — отказ в production.
- Файлы: `.env` 600 root:root (читает только systemd), `.env.migrate` 600 root:root. Unit: `UnsetEnvironment=POSTGRES_PASSWORD …` — пароля суперпользователя в окружении процесса нет.
- smoke: `/readyz` и основные страницы 200 — локально и по https.
- `/root/goanime.env.before-roles` удалён (`shred -u`) после проверки восстановления 2026-10-30; поиск пароля суперпользователя по /root /opt /etc /home /tmp /var/log /var/backups /srv /var/tmp — только `/opt/anime_go/.env`.
- Восстановление `goanime-20261030T052914Z.dump` в одноразовый контейнер: sha256 OK, строки совпали (anime=32, anime_genres=85, anime_relations=13, anime_studios=35, episodes=641, genres=12, studios=21, goose_db_version=7), версия 6. Порядок — см. backup-restore.md (роли до и после `pg_restore`, затем гранты 00006).

### Проверка полного отката 2026-10-30
Незакоммиченный сломанный релиз (бинарник сразу завершался; в unit добавлена строка `Environment=`, в Caddyfile — комментарий): `deploy.sh` → `deploy_rc=1`, «unit изменён → daemon-reload», «Caddyfile изменён → validate + reload», «все файлы совпадают с манифестом». sha256 `docker-compose.yml`, unit, Caddyfile, `bin/*`, `deploy/server/*`, `web+config+scripts`, `.env`, `.env.migrate` до и после — идентичны; контейнер БД не пересоздавался (тот же ID и время старта); goanime и caddy active; smoke loopback и HTTPS — OK.
