# Runbook: резервное копирование и восстановление (L1)

Требования: `docs/spec/backup-restore.md` (раздел 14). Состав на L1: **только БД PostgreSQL** (каталог, жанры, студии, эпизоды, `goose_db_version`). Медиафайлов на L1 нет; заглушки обложек — в репозитории (`web/static/placeholders`), конфигурация — в репозитории и `.env` (вне Git, хранится отдельно у владельца).

## Параметры L1 (предложение, утвердить владельцу)

| Параметр | Значение |
|---|---|
| RPO | 24 ч (контент меняется редко, только seed/миграции) |
| RTO | 1 ч |
| Частота | ежедневно + перед каждой миграцией |
| Хранение | 14 ежедневных + 4 недельных |
| Место | вне основного сервера (другой хост/объектное хранилище), отдельные учётные данные |
| Ответственный | владелец проекта |

## Создать копию

```bash
make backup            # = scripts/backup.sh → backups/goanime-<UTC>.dump + .sha256
```
`pg_dump -Fc --no-owner --no-privileges` из контейнера `db`. С L2 (ADR 0008) рядом — архив загруженных постеров `goanime-<UTC>.posters.tar.gz` + `.sha256` (каталог `media/uploads/posters`, переопределение `POSTER_DIR`); ротация удаляет его вместе с дампом; `restore-test.sh` проверяет его sha256 и что для каждого `poster_key` копии есть файл. Каталог `backups/` в `.gitignore`. Скопировать оба файла во внешнее хранилище.

## Тестовое восстановление (обязательно для приёмки уровня)

```bash
make restore-test      # = scripts/restore-test.sh [файл.dump]
```
Шаги скрипта: проверка `sha256` → отдельная временная БД с уникальным именем на запуск (`goanime_restore_test_<utc>_<pid>_<hex>`, `CREATE` без предварительного `DROP`) → `pg_restore --exit-on-error` → набор таблиц `public` берётся из живой схемы (`pg_tables`, без зашитого списка) и должен совпасть в копии (нет лишних и недостающих) → по каждой таблице число строк и md5 содержимого (строки упорядочены по тексту) → версия схемы goose → smoke-тест приложения на копии (порт 18081: `/readyz` 200, каталог отдаёт «Найдено: N») → удаление тестовой БД. Фиксировать вывод в журнале ниже.

## Восстановление production (аварийное)

1. Остановить приложение (`systemctl stop goanime` или аналог); Caddy может отдавать страницу обслуживания.
2. Проверить контрольную сумму копии: `sha256sum -c <файл>.sha256`.
3. Восстановить в новую БД `goanime_restored` (`pg_restore -d goanime_restored --no-owner --exit-on-error`), проверить количество строк и `goose status`.
4. Переключить `APP_DATABASE_URL` (роль `goanime_app`, не суперпользователь) на восстановленную БД (или переименовать БД), запустить приложение, проверить `/readyz`, главную и каталог.
5. Миграции после восстановления: `bin/migrate status` (под `.env.migrate`); дальше — только вперёд (forward-fix), см. «Миграции в production» ниже.

## Миграции в production: что разрешает код (единственное описание правила)
<a id="migrate-prod"></a>Источник истины — `internal/migrate/guard.go` (тест `guard_test.go`, соответствие этого раздела коду — `runbook_test.go`). `bin/migrate` берёт `MIGRATE_DATABASE_URL` (на сервере — из `/opt/anime_go/.env.migrate`, роль `goanime_migrator`); приложение — `APP_DATABASE_URL` из `.env` (роль `goanime_app`).

| Команда | `APP_ENV=dev` | другой не-prod (`staging` и т.п.) | `APP_ENV=prod`/`production` |
|---|---|---|---|
| `up`, `status` | разрешено | разрешено | разрешено |
| `down` | разрешено | только с `--force --confirm-env=<APP_ENV> --confirm-db=<БД>` | **разрешено** только с `--force --confirm-env=production --confirm-db=<имя БД из MIGRATE_DATABASE_URL>`, откатывает ровно одну версию |
| `reset`, `seed` | разрешено | только с теми же подтверждениями | **запрещено всегда** |

Во всех окружениях разрушающие команды (`down`/`reset`/`seed`) отклоняются, если `MIGRATE_DATABASE_URL` указывает на `goanime_app` или совпадает с `APP_DATABASE_URL`; пустой `APP_ENV` — отказ. Подтверждения можно передать и через `MIGRATE_CONFIRM_ENV`/`MIGRATE_CONFIRM_DB`.

Политика (не ограничение кода): в production предпочтительно восстановление из бэкапа или forward-fix новой миграцией; `down` — крайняя мера, только после свежего `scripts/backup.sh`:
```bash
cd /opt/anime_go && scripts/backup.sh && set -a && . ./.env.migrate && set +a && APP_ENV=production bin/migrate --force --confirm-env=production --confirm-db=<БД> down
```

## Журнал проверок

| Дата (UTC) | Копия | Размер | Результат | Длительность |
|---|---|---|---|---|
| 2026-10-29 | goanime-20261029T165224Z.dump (seed, схема v3) | 23 KB | OK: 7 таблиц совпали, smoke 200 / «Найдено: 16» | 5 с |

## Ротация
`make backup` удаляет копии сверх `BACKUP_KEEP` (по умолчанию 7, `0` — не удалять) вместе с `.sha256`. `make restore-test` без аргумента создаёт свежий дамп во временном каталоге и удаляет его после проверки.

## Роли и права при восстановлении (ADR 0003)
Дамп снят с `--no-owner --no-privileges`, но содержит `ALTER SCHEMA public OWNER TO goanime_migrator`, поэтому:
1. До `pg_restore`: `psql -v ON_ERROR_STOP=1 -d <БД> < scripts/db/roles.sql` (создаёт роли; иначе `role "goanime_migrator" does not exist`).
2. `pg_restore --exit-on-error -d <БД> <дамп>`; затем снова `roles.sql` (владелец всех объектов — `goanime_migrator`).
3. Гранты `goanime_app` не входят в дамп: применить под `SET ROLE goanime_migrator` строки `REVOKE`/`GRANT` из блоков Up `db/migrations/00006_app_role_grants.sql`, `00007_admin_auth.sql` и `00008_admin_totp.sql` (goose считает миграции уже применёнными; `CREATE TABLE` не повторять). Без этого у `goanime_app` нет прав и страницы отдают 503, а вход администратора не работает.
4. Проверить `scripts/db/inspect-privileges.sql`: SELECT на 7 таблиц каталога и `admin_users` (+UPDATE TOTP-колонок), SELECT+INSERT (+UPDATE отдельных колонок) на `admin_sessions`, `login_throttle`, `admin_recovery_codes`, остальное f.
5. Секреты TOTP в дампе зашифрованы `APP_TOTP_KEY` (не входит в дамп): при восстановлении на другой сервер нужен тот же ключ из резервной копии `.env`; без него — `bin/admin totp-reset` каждому администратору (ADR 0006).
Проверено 2026-10-30 на `goanime-20261030T052914Z.dump` в одноразовом контейнере.

### restore-test: уборка и проверка на сервере 2026-10-30
Временная БД удаляется, только если создана этим запуском (флаг `CREATED=1` после успешного `CREATE`): существующую или чужую БД скрипт не трогает, параллельные запуски не мешают друг другу. Процесс smoke, временный бинарник и временный дамп удаляются при любом выходе (trap EXIT; INT/TERM/ERR завершают скрипт через него), уборка идемпотентна. `RESTORE_TEST_FAIL_AT=restore` — намеренный сбой после создания БД. На сервере скрипт входит в релиз (`scripts/restore-test.sh`, без go — smoke на `bin/web`).
Сервер: 8 таблиц (включая `anime_relations`), строки и md5 совпали, версия 6, smoke `/readyz 200`, «Найдено: 30», 5 с — OK. Намеренный сбой: rc=1, в `\l` только goanime, postgres, template0, template1; временных файлов нет.
