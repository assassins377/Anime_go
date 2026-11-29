# Тестовый сервер: lainlinux.ru (177.177.220.198)

Публичный домен задаётся в `/opt/anime_go/.env` (`APP_BASE_URL`, `APP_WEBAUTHN_RP_ID`, `APP_WEBAUTHN_ORIGINS`). Caddyfile в релизе использует `{$SITE_DOMAIN}`: `install.sh` берёт хост из `SITE_DOMAIN` / `APP_DOMAIN` / `PUBLIC_URL` / `APP_BASE_URL` и пишет `/etc/caddy/site-domain.env` (без секретов) для unit Caddy. Бренд на страницах — Hentaiplus. Прежний домен hentaiplus.com.ru на сети фильтруется по Host/SNI, в Caddy его нет (ACME по нему не запрашивается).

SSH: `ssh iron-179` (root, ключ `~/.ssh/iron_179`; вход по паролю выключен).
ОС Ubuntu 26.04, 1 CPU, 2 ГБ RAM + swap 2 ГБ (`/swapfile`), ufw: открыты 22, 80, 443.

## Что где
- `/opt/anime_go` — релиз: `bin/web`, `bin/migrate`, `web/static`, `config`, `docker-compose.yml`, `scripts/backup.sh`.
- `/opt/anime_go/.env` — секреты (600 root:root, читает только systemd). Не коммитить. APP_ENV=production, APP_BASE_URL=https://lainlinux.ru, APP_HSTS=true, `APP_CONTACT_EMAIL` (контакт владельца на юр. страницах; до публичного запуска обязателен, пока не задан), `APP_DATABASE_URL` (роль `goanime_app`), `POSTGRES_*` (нужны только docker compose).
- `/opt/anime_go/.env.migrate` — `MIGRATE_DATABASE_URL` (роль `goanime_migrator`), 600 root:root; читают только `deploy.sh`/`bin/migrate`.
- `/opt/anime_go/.env.worker` — `WORKER_DATABASE_URL` (роль `goanime_worker`), 600 root:root; читает только systemd для `goanime-media-worker` (раздел «Видео»).
- PostgreSQL 17 — docker compose (`anime_go-db-1`), порт только `127.0.0.1:5433`, том `anime_go_pgdata`.
- Приложение — systemd `goanime.service` (пользователь `goanime`, 127.0.0.1:8081, Restart=always).
- Caddy (apt) — `/etc/caddy/Caddyfile` из `deploy/server/Caddyfile`: HTTPS Let's Encrypt, www → apex, HTTP → HTTPS. Лог `/var/log/caddy/goanime.log` (срок 15 дней, см. «Журналы»).
- Бэкап — `goanime-backup.timer` (03:15 по Якутску, ADR 0028) запускает `scripts/backup.sh /opt/anime_go/backups`, `BACKUP_KEEP` по умолчанию 3 (ADR 0082; раньше 7), состояние `/var/lib/goanime/backup.prom`. Если на сервере ещё есть старый `/etc/cron.d/goanime-backup` (03:30) — отключить, чтобы не снимать копию дважды.

## Обновление
`deploy/server/deploy.sh` (с машины разработчика): собирает linux/amd64 бинарники, отправляет архив (~10 МБ), ставит unit и Caddyfile, поднимает БД, `migrate up`, перезапускает сервис.

## Проверка готовности (автоматически в deploy.sh)
Решающие проверки — на сервере (`deploy/server/install.sh`): `scripts/smoke.sh http://127.0.0.1:8081` (провал → полный откат комплекта), затем `scripts/smoke.sh $PUBLIC_URL` с сервера через Caddy/HTTPS (3 попытки на страницу; провал → exit 1; откат, только если в релизе менялся Caddyfile). Проверка с машины деплоя (60 с на /readyz, 3 попытки, 30 с на запрос) — только ПРЕДУПРЕЖДЕНИЕ; `STRICT_REMOTE_SMOKE=1` делает её обязательной.

После рестарта `deploy.sh` на сервере запускает `scripts/smoke.sh http://127.0.0.1:8081`: ждёт `/readyz` = 200 до 30 с (`SMOKE_READY_TIMEOUT`), затем проверяет код и маркер в теле у `/`, `/catalog`, `/search?q=вож`, `/anime/frieren` (`SMOKE_SLUG`), `/help`, 404 для несуществующего тайтла и CSS по ссылке с главной (≈8 запросов — лимит частоты, burst 20, не задевается). Затем тот же smoke снаружи через Caddy (`PUBLIC_URL`, по умолчанию https://lainlinux.ru).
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
- Вручную: `ssh iron-179 /opt/anime_go/scripts/smoke.sh` или `scripts/smoke.sh https://lainlinux.ru`. Коды: 1 — не готов `/readyz`, 2 — провалилась страница.

## Проверка
`curl -I https://lainlinux.ru/` → 303 на `/age`; `/readyz` → 200.
Логи: `journalctl -u goanime -f`, `journalctl -u caddy`.

## Журналы: срок хранения 15 дней (ADR 0009)
Ставит `install.sh` при каждом деплое (только если конфиг изменился), вне релиза — откат их не трогает:
- `/etc/logrotate.d/goanime` — журнал доступа Caddy: раз в сутки, 14 архивов `goanime.log.N[.gz]`; в Caddyfile `roll_disabled`.
- `/etc/systemd/journald.conf.d/60-goanime-retention.conf` — journald всего сервера: `MaxFileSec=1day`, `MaxRetentionSec=14day`.
- `/etc/rsyslog.d/10-goanime.conf` — только если есть rsyslog: сообщения `goanime` и `caddy` не пишутся в `/var/log/syslog`.

Предупреждение деплоя «срок хранения журналов применён не полностью» — проверить вручную:
```bash
ssh iron-179 'logrotate -d /etc/logrotate.d/goanime 2>&1 | grep -iE "error|rotating pattern"; \
  systemd-analyze cat-config systemd/journald.conf | grep -E "MaxFileSec|MaxRetentionSec"; \
  journalctl --header | grep -m1 "Head timestamp"; journalctl --disk-usage; \
  command -v rsyslogd && rsyslogd -N1; ls -la /var/log/caddy/'
```
Ожидание: ошибок logrotate нет; `MaxFileSec=1day`, `MaxRetentionSec=14day`; самая старая запись journald — не старше 15 дней (через 15 дней после установки); в `/var/log/caddy` не больше 15 файлов `goanime.log*`, владелец `caddy`.
Копии сообщений `goanime`/`caddy` в `/var/log/syslog*`, сделанные до установки, уходят по ротации rsyslog (до 4 недель). Где они есть: `ssh iron-179 'grep -lE " (goanime|caddy)\[" /var/log/syslog*'`; файлы общие с другими службами, поэтому не удаляются автоматически.

## Первичная настройка (уже сделана)
swap 2 ГБ; `ufw allow 22,80,443/tcp && ufw enable`; `apt install docker.io docker-compose-v2 caddy`;
`useradd -r goanime`; `.env` со случайным паролем (`openssl rand -hex 24`); deploy.sh. Данные на сервер переносятся восстановлением дампа (backup-restore.md). Что `bin/migrate` разрешает в production (seed/reset, down с подтверждениями) — единое описание в [backup-restore.md → «Миграции в production»](backup-restore.md#migrate-prod).

## Вход администратора (L2 этап 1, ADR 0005)
Включён только при `APP_ADMIN=true` и `APP_TOTP_KEY` (base64, 32 байта; ключ шифрования секретов TOTP, ADR 0006) в `/opt/anime_go/.env` (на тестовом сервере включён; без переменной `/login` и `/admin` отдают 404). Вход по прямой ссылке `https://lainlinux.ru/login` (после подтверждения возраста), кнопки «Войти» на сайте нет. Учёток по умолчанию нет.

Учётки — только `bin/admin` под ролью-мигратором (пароль спрашивается дважды без эха, нигде не печатается):
```bash
ssh -t iron-179
cd /opt/anime_go && set -a && . ./.env.migrate && set +a
bin/admin create <имя>     # имя: 3–32 символа a-z 0-9 . _ -; пароль 12–256 байт
bin/admin list             # имя, роль, заблокирована, создана, активных сессий, ключей
bin/admin passwd <имя>     # смена пароля + отзыв сессий
bin/admin disable <имя>    # блокировка + отзыв сессий (enable — разблокировать)
bin/admin revoke <имя>     # выйти со всех устройств
bin/admin totp-reset <имя> # потерян телефон/коды: сброс TOTP, при следующем входе — новая настройка
bin/admin delete <имя>
bin/admin passkey-enroll <имя> # код регистрации первого ключа (15 мин, один раз; печатается один раз) → https://<домен>/admin/enroll
bin/admin passkey-reset <имя>  # утеряны все ключи: удалить ключи, отозвать коды и сессии; затем passkey-enroll
bin/admin cleanup          # старые сессии и счётчики неудачных входов
bin/admin publication off  # выключатель публикации в БД: сразу, и для ручного SQL (on — включить, status — состояние; ADR 0028)
```
Второй фактор (ADR 0006): после пароля `/admin` недоступен. Первый вход (или после `totp-reset`) — `/admin/totp/setup`: QR-код для приложения-аутентификатора (или ключ вручную), ввести код, **сохранить 10 кодов восстановления** (показываются один раз). Дальше каждый вход: пароль → `/admin/totp` → код из приложения или код восстановления. 5 неверных кодов за 15 мин — выход и 429.

Ключ `APP_TOTP_KEY` создаётся один раз (`printf 'APP_TOTP_KEY=%s\n' "$(openssl rand -base64 32)" >> .env`, не печатать) и хранится в резервной копии вне сервера отдельно от дампов БД: без него секреты TOTP не расшифровать — останется только `totp-reset`.

Админка каталога (ADR 0007): `/admin` — тайтлы (поиск, «Добавить тайтл»), карточка тайтла — правка, публикация, эпизоды, удаление; `/admin/audit` — журнал действий (время UTC). Новый тайтл и эпизод создаются черновиком и на сайте не видны до «Опубликовать». **Снятие с публикации и удаление** спрашивают текущий код из приложения-аутентификатора (каждый код — один раз; 5 неверных — выход). Журнал из приложения изменить нельзя; посмотреть из консоли: `set -a && . ./.env && set +a && docker compose exec -T db psql -X -U "$POSTGRES_USER" -d "$POSTGRES_DB" -c 'SELECT at, actor, action, object_type, object_id FROM admin_audit_log ORDER BY id DESC LIMIT 20'`.

Постеры, жанры, студии, связи, «Подборка» (ADR 0008): постер загружается на карточке тайтла (JPEG/PNG/WebP до 5 МБ; сохраняется перекодированный WebP до 600×900 в `/opt/anime_go/media/uploads/posters/<случайный ключ>.webp`; старые `.jpg` переводит `bin/admin posters-webp` — его вызывает `install.sh` при деплое, вручную: `set -a; . ./.env.migrate; set +a; APP_POSTER_UPLOAD_DIR=/opt/anime_go/media/uploads/posters bin/admin posters-webp && chown -R goanime:goanime media/uploads/posters`, каталог создаёт `install.sh`, запись — только `goanime`). Каталог входит в `scripts/backup.sh` (`backups/goanime-<UTC>.posters.tar.gz` + `.sha256`); восстановление: `tar -xzf <архив> -C /opt/anime_go/media/uploads/posters && chown -R goanime:goanime /opt/anime_go/media/uploads/posters`. Справочники — `/admin/genres`, `/admin/studios`.

Резервная копия: `systemctl list-timers goanime-backup.timer`, `journalctl -u goanime-backup`.

Обслуживание: `goanime-maintenance.timer` раз в сутки в 04:30 по Якутску (19:30 UTC) запускает `/usr/local/lib/goanime/maintenance.sh` → `bin/admin cleanup`, `audit-purge`, `posters-gc` (файлы постеров без ссылки старше 24 ч) и `avatars-gc` (осиротевшие файлы в `avatars/pending/` старше 24 ч, ADR 0079; команды, которых нет в откаченном `bin/admin`, пропускаются; журнал старше 365 дней; срок — `systemctl edit goanime-maintenance` → `[Service]` `Environment=AUDIT_RETENTION_DAYS=730`, допустимо 30–36500). Проверка: `systemctl list-timers goanime-maintenance.timer`, `journalctl -u goanime-maintenance`. Вручную: `set -a; . ./.env.migrate; set +a; bin/admin audit-purge`. Каждое действие `bin/admin` (кроме `list`) записывается в журнал с автором `cli:<пользователь>`.

Лимиты: 5 неудач на имя за 15 мин — имя временно заперто (сообщение то же, что при неверном пароле); 20 неудач с адреса за 15 мин — 429. Сессия: 12 ч максимум, 30 мин простоя. Логи: `journalctl -u goanime | grep "admin login"`.

## Постеры (только тестовый сервер)
`/opt/anime_go/media/posters/<slug>.webp` — обложки с AniList (поиск по idMal, проверка года), webp шириной 480.
Скачать/обновить: `scp deploy/server/fetch-posters.sh iron-179:/tmp/ && ssh iron-179 bash /tmp/fetch-posters.sh && ssh iron-179 systemctl restart goanime`.
Приложение читает список при старте (`APP_POSTERS_DIR`); нет файла — SVG-заглушка. Отдаёт **приложение** за возрастным барьером (`/media/posters/*`, `Cache-Control: private`, `Vary: Cookie`); без cookie `age_ok`: картинка/curl → 403, переход в браузере → 303 `/age`. Caddy файлы с диска не раздаёт (R12, ADR 0001). Файлы должны быть читаемы пользователем `goanime`. В git не хранятся.
Проверка: `curl -so /dev/null -w '%{http_code}' https://lainlinux.ru/media/posters/frieren.webp` → 403; после подтверждения на `/age` (подписанная cookie, не вручную `age_ok=v1`) → 200 `image/webp`. Ключ и ротация: [age-gate-key.md](age-gate-key.md).

## Роли БД (ADR 0003): текущее состояние
- Приложение (`goanime.service`) ходит в БД только ролью `goanime_app` через `APP_DATABASE_URL` из `.env`: SELECT на 7 таблиц каталога и `admin_users`; на `anime`/`episodes` дополнительно INSERT, DELETE и UPDATE отдельных колонок (админка, 00010); `admin_audit_log` — только SELECT, INSERT; на `admin_sessions`/`login_throttle`/`admin_recovery_codes` — SELECT, INSERT и UPDATE отдельных колонок, на `admin_users` — UPDATE только TOTP-колонок (миграции 00007/00008, ADR 0005/0006); `rolconnlimit=50`, `statement_timeout=5s`. Вне dev сервис не стартует под ролью шире (`internal/dbrole`). Старой переменной без префикса `APP_` в `.env` нет, релиз её не читает.
- Миграции — `bin/migrate` под `goanime_migrator` (владелец схемы) через `MIGRATE_DATABASE_URL` из `.env.migrate`; `deploy.sh` без `.env.migrate` останавливается до перезапуска сервиса.
- Суперпользователь (`POSTGRES_USER`/`POSTGRES_PASSWORD` в `.env`) нужен только docker compose, бэкапу/восстановлению и `scripts/db/roles.sql`. В процесс приложения не попадает: в unit `UnsetEnvironment=POSTGRES_USER POSTGRES_PASSWORD MIGRATOR_DB_PASSWORD APP_DB_PASSWORD MIGRATE_DATABASE_URL ADMIN_DATABASE_URL`.
- `APP_ENV=production`: правила `bin/migrate` — [backup-restore.md → «Миграции в production»](backup-restore.md#migrate-prod) (кратко: reset/seed запрещены всегда, down — одна версия с полным подтверждением, предпочтительно восстановление из бэкапа).
- Проверка прав (в любой момент):
  ```bash
  ssh iron-179 'cd /opt/anime_go && set -a && . ./.env && set +a && docker compose exec -T db psql -X -U "$POSTGRES_USER" -d "$POSTGRES_DB" < scripts/db/inspect-privileges.sql'
  ```
  Ожидание: `goanime_app` — все атрибуты false, `app_create=f`, `public_create=f`, на 7 таблиц каталога и `admin_users` только `sel=t`, на `admin_sessions`/`login_throttle` — `sel`, `ins` (+UPDATE колонок), `goose_db_version` и последовательности — всё `f`; владелец всех объектов — `goanime_migrator`; функций с EXECUTE для PUBLIC нет.
- Новый сервер с нуля: роли — `scripts/db/roles.sql` + пароли через `\getenv` (как в истории ниже), затем `.env`/`.env.migrate` с DSN выше и `deploy.sh`.

## История: переход на роли — выполнено 2026-10-30, не повторять
Кратко, что было сделано на действующем сервере (релиз bd7204b): бэкап → `scripts/db/roles.sql` под суперпользователем → пароли `goanime_migrator`/`goanime_app` (`openssl rand -hex 24`, через `\getenv`, без argv) → `.env.migrate` с `MIGRATE_DATABASE_URL`, в `.env` старая строка суперпользователя заменена на `APP_DATABASE_URL` роли `goanime_app` → `deploy.sh` (миграция 00006 с GRANT SELECT под мигратором) → проверка прав. Старый файл окружения удалён (`shred -u`). Результаты:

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

## Видео: исходники и media-worker (L2 этапы 5–6, ADR 0011, 0012)
После успешной проверки воркер сам ставит задачу «Нарезка HLS»: 480p и 720p (без увеличения кадра; исходник ниже 720 строк — только 480p), H.264 + AAC, сегменты fMP4 по 6 с, в `/opt/anime_go/media/hls/<ключ>/` (`goanime-media`, 0750/0640). На 1 CPU нарезка идёт примерно в реальном времени или медленнее (см. ADR 0012); на это время сайт работает с оставшимися 20 % CPU. Ошибки — `/admin/media?state=failed` («Ошибки обработки», кнопка «Повторить»). Выключатель обработки — `MEDIA_PROCESSING=false` в `.env.worker` или `systemctl stop goanime-media-worker`; потоки x264 — `MEDIA_THREADS` (по умолчанию 1). Место: HLS занимает около 1,6 ГБ на час видео (оба профиля) — следить за `df -h /opt`.
Исходное видео загружается только с сервера (через сайт — нет). Воркер `goanime-media-worker.service` (пользователь `goanime-media`, роль БД `goanime_worker`) проверяет файл: ffprobe (формат, видеопоток, кодек, кадр, длительность) и декодирование первых 30 с. Результат — в админке: `/admin/media` и блок «Исходное видео» на странице эпизода (повторить/отменить задачу).

Первичная настройка (один раз):
```bash
ssh -t iron-179
apt install -y ffmpeg
cd /opt/anime_go
# Пароль роли воркера (в Git и в .env приложения не хранится); роли и пароли — от суперпользователя БД:
set -a; . ./.env; set +a
export WORKER_DB_PASSWORD=$(openssl rand -hex 24)   # пароли передаются по имени переменной, не в argv
docker compose exec -T -e PGUSER="$POSTGRES_USER" -e PGDATABASE="$POSTGRES_DB" -e MIGRATOR_DB_PASSWORD -e APP_DB_PASSWORD -e WORKER_DB_PASSWORD db bash /goanime-db/setup-roles.sh
umask 077; printf 'WORKER_DATABASE_URL=postgres://goanime_worker:%s@127.0.0.1:5433/%s?sslmode=disable\n' "$WORKER_DB_PASSWORD" "$POSTGRES_DB" > .env.worker
unset WORKER_DB_PASSWORD
systemctl enable --now goanime-media-worker && journalctl -u goanime-media-worker -n 20 --no-pager
```
`install.sh` при каждом деплое: применяет `scripts/db/roles.sql` (идемпотентно, до миграций), создаёт пользователя/группу `goanime-media` и каталог `media/sources` (`root:goanime-media`, 0750), ставит unit; сервис включается и перезапускается, только если есть `.env.worker`. Unit вне комплекта релиза (как таймер обслуживания); при откате на релиз без `bin/media-worker` сервис останавливается.

Загрузка исходника (MP4/MOV или MKV/WebM, до 8 ГиБ — `MEDIA_MAX_BYTES`):
```bash
rsync --partial --progress серия.mkv iron-179:/root/incoming/   # обрыв — повторить ту же команду
ssh -t iron-179
cd /opt/anime_go && set -a && . ./.env.migrate && set +a
APP_MEDIA_DIR=/opt/anime_go/media bin/admin media-import <id эпизода> /root/incoming/серия.mkv            # id — из адреса /admin/episodes/<id>
APP_MEDIA_DIR=/opt/anime_go/media bin/admin media-import <id эпизода> /root/incoming/серия-v2.mkv --replace # замена
rm /root/incoming/серия.mkv   # копия уже в media/sources/<случайный ключ>
```
Выключатель обработки: `MEDIA_PROCESSING=false` в `.env.worker` + `systemctl restart goanime-media-worker` (задачи не берутся) или `systemctl stop goanime-media-worker`. Логи: `journalctl -u goanime-media-worker`. Задача, упавшая из-за ошибки во входном файле (не видео, нет видеопотока, повреждён), не повторяется автоматически; временные ошибки — до 3 попыток (через 30 с, 2 мин). Исходники в резервную копию пока не входят (ADR 0011, «Последствия»).

## GeoIP-база для территорий прав (ADR 0022)
Ставит и обновляет `goanime-geoip.timer` (3-е число месяца, 05:15 Якутск/Чита): `scripts/update-geoip.sh` скачивает DB-IP «IP to Country Lite» (MMDB, CC BY 4.0) со страницы https://db-ip.com/db/download/ip-to-country-lite, сверяет MD5/SHA1 несжатого файла, проверяет `bin/admin geoip-check`, атомарно кладёт в `/opt/anime_go/geoip/dbip-country-lite.mmdb`, при необходимости дописывает `APP_GEOIP_DB` и перезапускает приложение. Состояние — `/var/lib/goanime/geoip.prom`. Вручную: `systemctl start goanime-geoip.service`. Битый файл — сервис не стартует; откат — прежний файл и перезапуск. Без базы зрители видят только материал с правами `WW`.
## Ключи доступа администратора (ADR 0023)
Выключены, пока в `/opt/anime_go/.env` нет `APP_WEBAUTHN_RP_ID=lainlinux.ru` и `APP_WEBAUTHN_ORIGINS=https://lainlinux.ru` (точно схема и хост, без `/`). Неверное значение — сервис не стартует. После `systemctl restart goanime`: войти с кодом → «Ключи доступа» → название + свежий код → подтвердить на устройстве. Перед этим — ручная проверка в браузерах на тестовой учётке (не выполнялась). Утеря устройства: вход по коду TOTP и удаление ключа в «Ключи доступа»; утеря всего — `bin/admin totp-reset` (ключи без TOTP не работают).

Обязательный ключ (ADR 0027): сначала каждому Admin и Moderator — `bin/admin passkey-enroll <имя>` и регистрация ключа на `/admin/enroll` (проверить в `bin/admin list`: «активных без ключа доступа: 0»), затем `APP_ADMIN_PASSKEY_REQUIRED=true` (необязательно `APP_ADMIN_FALLBACK_TTL=1h`) в `/opt/anime_go/.env` и `systemctl restart goanime`. Учётка с ключом после этого входит только ключом; без ключа — по коду, сессия до 1 ч (`auth.mfa_fallback` в журнале). Утеря всех ключей — `bin/admin passkey-reset <имя>`, затем `passkey-enroll`. Модераторов создаёт Admin: «Персонал» → имя + свежий код; пароль показывается один раз; блокировка — `bin/admin disable <имя>`.
