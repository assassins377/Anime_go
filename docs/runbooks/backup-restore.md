# Runbook: резервное копирование и восстановление (L1)

Требования: `docs/spec/backup-restore.md` (раздел 14). Состав на L1: **только БД PostgreSQL** (каталог, жанры, студии, эпизоды, `goose_db_version`). Медиафайлов на L1 нет; заглушки обложек — в репозитории (`web/static/placeholders`), конфигурация — в репозитории и `.env` (вне Git, хранится отдельно у владельца).

## Целевые показатели восстановления (утверждено владельцем 2026-12-03)

| Параметр | Значение |
|---|---|
| RPO | **24 ч** — ежедневный бэкап покрывает целевую потерю данных |
| RTO | **24 ч** — с запасом на переезд на новый VPS и возможные перебои связи. Плановый или ручной restore-test БД на srv177 занимает ~43 с; это длительность самой проверки, а не целевой RTO |
| Частота | ежедневно (`goanime-backup.timer`, 03:15 Asia/Yakutsk, `Persistent=true`, случайная задержка до 10 мин) и перед миграциями / выкладкой |
| Хранение | **3 локальные копии** (`BACKUP_KEEP`, ADR 0082) и **30 дней** во внешнем S3 (`BACKUP_OFFSITE_KEEP_DAYS`) |
| Место | локально `/opt/anime_go/backups` на srv177; внешняя копия — Timeweb S3, шифрование age, префикс `goanime/<метка UTC>/`, отдельные учётные данные (не секреты приложения). Подробности — в разделе «Off-site копия» ниже |
| Ответственный за инциденты | владелец проекта, контакт `lainlinux@lainlinux.ru` (туда же письма Alertmanager, см. `docs/runbooks/monitoring.md`) |

## Создать копию

```bash
make backup            # = scripts/backup.sh → backups/goanime-<UTC>.dump + .sha256
```
`pg_dump -Fc --no-owner --no-privileges` из контейнера `db`. С L2 (ADR 0008) рядом — архив загруженных постеров `goanime-<UTC>.posters.tar.gz` + `.sha256` (каталог `media/uploads/posters`, переопределение `POSTER_DIR`); ротация удаляет его вместе с дампом; `restore-test.sh` проверяет его sha256 и что для каждого `poster_key` копии есть файл. Каталог `backups/` в `.gitignore`. Скопировать оба файла во внешнее хранилище.

На сервере копию снимает `goanime-backup.timer` каждый день в 03:15 по Якутску (`Persistent=true`, случайная задержка до 10 мин) — `scripts/backup.sh /opt/anime_go/backups`, состояние в `/var/lib/goanime/backup.prom`. При `BACKUP_OFFSITE=1` тот же прогон шифрует файлы age и загружает их в Timeweb S3. Проверка: `systemctl list-timers goanime-backup.timer`, `journalctl -u goanime-backup`. Вручную: `cd /opt/anime_go && scripts/backup.sh`.

Состояние для метрик (ADR 0028): после успешной копии `scripts/backup.sh` атомарно пишет `BACKUP_STATUS_FILE` (по умолчанию `APP_BACKUP_STATUS_FILE` из `.env`, иначе `<каталог>/goanime_backup.prom`): время успеха, размер копии; при любом провале — время провала (время успеха сохраняется). Алерты `GoanimeBackupStale` (нет успеха > 2 суток), `GoanimeBackupFailed` — `docs/runbooks/monitoring.md`. `restore-test.sh` пишет состояние своей временной копии во временный каталог, рабочий файл не трогает.

Перед записью файлов копии `scripts/backup.sh` проверяет свободное место (ADR 0082): `size = max(размер последней локальной копии goanime-<UTC>.* , сумма живых каталогов media/posters/avatars/frames)`; `need = 3 × size + BACKUP_DISK_MARGIN` (запас по умолчанию 512 МиБ). Три размера — новая копия + шифротекст off-site + скачка для сверки. `avail` — минимум на ФС каталога копий и `BACKUP_TMPDIR`. Если `avail < need`, скрипт выходит с ошибкой, пишет метрику провала и ничего не пишет в каталог копий (чтобы не словить ENOSPC в середине). Off-site хранение по-прежнему `BACKUP_OFFSITE_KEEP_DAYS` (по умолчанию 30).

## Тестовое восстановление (обязательно для приёмки уровня)

```bash
make restore-test      # = scripts/restore-test.sh [файл.dump]
```
Шаги скрипта: проверка `sha256` → отдельная временная БД с уникальным именем на запуск (`goanime_restore_test_<utc>_<pid>_<hex>`, `CREATE` без предварительного `DROP`) → `pg_restore --exit-on-error` → набор таблиц `public` берётся из живой схемы (`pg_tables`, без зашитого списка) и должен совпасть в копии (нет лишних и недостающих) → по каждой таблице число строк и md5 содержимого (строки упорядочены по тексту; у таблиц с триггером `*_append_only` — срез живых строк с `id <= max(id)` копии и проверка, что строки источника с меткой строго раньше метки дампа `goanime-YYYYMMDDTHHMMSSZ` есть в копии, ADR 0083) → версия схемы goose → smoke-тест приложения на копии (свободный порт из 18081–18999, `/readyz` 200, каталог отдаёт «Найдено: N»; `APP_METRICS_ADDR` для smoke пустой, чтобы не столкнуться с метриками живого `goanime.service` на 127.0.0.1:9101; `APP_MAIL` и `APP_SMTP_*` / `APP_MAIL_FROM` / `APP_MAIL_OUTBOX` пустые, почта выключена и писем нет) → удаление тестовой БД. Фиксировать вывод в журнале ниже.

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
`make backup` удаляет копии сверх `BACKUP_KEEP` (по умолчанию 3, ADR 0082; `0` — не удалять) вместе с `.sha256` и соседними архивами media/постеров/аватаров/кадров. `make restore-test` без аргумента создаёт свежий дамп во временном каталоге и удаляет его после проверки.

## Роли и права при восстановлении (ADR 0003)
Дамп снят с `--no-owner --no-privileges`, но содержит `ALTER SCHEMA public OWNER TO goanime_migrator`, поэтому:
1. До `pg_restore`: `psql -v ON_ERROR_STOP=1 -d <БД> < scripts/db/roles.sql` (создаёт роли; иначе `role "goanime_migrator" does not exist`).
2. `pg_restore --exit-on-error -d <БД> <дамп>`; затем снова `roles.sql` (владелец всех объектов — `goanime_migrator`).
3. Гранты `goanime_app` и `goanime_worker` не входят в дамп: применить под `SET ROLE goanime_migrator` строки `REVOKE`/`GRANT` из блоков Up всех миграций, где они есть (`00006`–`00024`, включая поздние таблицы зрителей, feedback, WebAuthn, passkey, `kill_switches`; `00016_content_rights.sql` — права на `content_rights` и `episode_rights_ok`) (goose считает миграции уже применёнными; `CREATE TABLE` не повторять). Без этого у `goanime_app` нет прав и страницы отдают 503, а вход администратора не работает.
4. Проверить `scripts/db/inspect-privileges.sql`: SELECT на 7 таблиц каталога и `admin_users` (+UPDATE TOTP-колонок), SELECT+INSERT (+UPDATE отдельных колонок) на `admin_sessions`, `login_throttle`, `admin_recovery_codes`, остальное f.
5. Секреты TOTP в дампе зашифрованы `APP_TOTP_KEY` (не входит в дамп): при восстановлении на другой сервер нужен тот же ключ из резервной копии `.env`; без него — `bin/admin totp-reset` каждому администратору (ADR 0006).
Проверено 2026-10-30 на `goanime-20261030T052914Z.dump` в одноразовом контейнере.

### restore-test: уборка и проверка на сервере 2026-10-30
Временная БД удаляется, только если создана этим запуском (флаг `CREATED=1` после успешного `CREATE`): существующую или чужую БД скрипт не трогает, параллельные запуски не мешают друг другу. Процесс smoke, временный бинарник и временный дамп удаляются при любом выходе (trap EXIT; INT/TERM/ERR завершают скрипт через него), уборка идемпотентна. `RESTORE_TEST_FAIL_AT=restore` — намеренный сбой после создания БД. На сервере скрипт входит в релиз (`scripts/restore-test.sh`, без go — smoke на `bin/web`).
Сервер: 8 таблиц (включая `anime_relations`), строки и md5 совпали, версия 6, smoke `/readyz 200`, «Найдено: 30», 5 с — OK. Намеренный сбой: rc=1, в `\l` только goanime, postgres, template0, template1; временных файлов нет.

## Видео и постеры в копии (L2, 2026-11-05)
`scripts/backup.sh` после дампа БД кладёт рядом:
- `goanime-<UTC>.posters.tar.gz` — каталог `POSTER_DIR` (по умолчанию `APP_POSTER_UPLOAD_DIR`, иначе `media/uploads/posters`);
- `goanime-<UTC>.avatars.tar.gz` — каталог `AVATAR_DIR` (по умолчанию `APP_AVATAR_UPLOAD_DIR`, иначе `media/uploads/avatars`), если каталог есть; в архив входит подкаталог `pending/` — аватары на проверке (ADR 0076); `restore-test.sh` сверяет `<key>.webp` для каждого `avatar_key` и `pending/<key>.webp` для каждого `avatar_pending_key`;
- `goanime-<UTC>.frames.tar.gz` — каталог `FRAME_DIR` (по умолчанию `APP_FRAME_UPLOAD_DIR`, иначе `media/uploads/frames`), если каталог есть (ADR 0073); `restore-test.sh` сверяет sha256 и что для каждого `anime_frames.key` есть `<key>.webp` и `<key>-thumb.webp`;
- `goanime-<UTC>.media.tar` — `hls/` и `sources/` из `MEDIA_DIR` (по умолчанию `APP_MEDIA_DIR`), без временных `.tmp-*`; tar без сжатия (видео уже сжато); `BACKUP_MEDIA_SOURCES=0` — без исходников;
- `goanime-<UTC>.media.sha256sums` — опись sha256 каждого файла; `goanime-<UTC>.media.tar.sha256` — суммы архива и описи.

Порядок «сначала БД, потом файлы»: HLS, собранный после дампа, в копии лишний (без строки в БД) и не мешает; если между дампом и архивом прошёл `--replace`, restore-test это обнаружит (нет каталога для `hls_key`) — копию повторить.

`scripts/restore-test.sh` дополнительно: проверка sha256 архива и описи → распаковка в **новый** временный каталог внутри `RESTORE_TMPDIR` (иначе `BACKUP_TMPDIR`; с аргументом-дампом по умолчанию `<каталог дампа>/.tmp`, без аргумента — `<репозиторий>/backups/.tmp`, права 0700; на srv177 это `/opt/anime_go/backups/.tmp`, не `/tmp`: там tmpfs ~445 МБ, меньше `media.tar`) → `sha256sum -c` по описи → для каждой строки `media_sources` копии есть `sources/<storage_key>`, для каждого `hls_key` — `hls/<key>/master.m3u8`, все плейлисты профилей и все init/сегменты, на которые они ссылаются. Подкаталог запуска удаляется при выходе, сам `.tmp` и чужие файлы в нём не трогаются. Ссылки в БД без архива — «копия неполная», ошибка.

Восстановление на сервере: распаковать `media.tar` в пустой `APP_MEDIA_DIR` (владелец `goanime-media`, группа и права — как в `install.sh`), постеры — в `APP_POSTER_UPLOAD_DIR`, аватары — в `APP_AVATAR_UPLOAD_DIR`, кадры — в `APP_FRAME_UPLOAD_DIR`.

Проверка копии на srv177 (после выкладки, живую БД не меняет; распаковка `media.tar` идёт в `/opt/anime_go/backups/.tmp`):
```bash
cd /opt/anime_go && scripts/restore-test.sh /opt/anime_go/backups/goanime-<UTC>.dump
```

## Плановая проверка (ADR 0078)

Таймер `goanime-restore-test.timer` — каждое воскресенье в 05:30 Asia/Yakutsk (это же Asia/Chita, UTC+9), `RandomizedDelaySec=10min`, после ночного бэкапа (03:15) и обслуживания (04:30). Сервис `goanime-restore-test.service` — oneshot, тот же пользователь, что у бэкапа (root), `Nice=10`, `IOSchedulingClass=idle`. `scripts/run-restore-test.sh` выбирает самый новый локальный `goanime-*.dump` (метка UTC в имени) и вызывает `restore-test.sh` с этим файлом (новую копию не снимает). Временные файлы — `RESTORE_TMPDIR` / `BACKUP_TMPDIR` = `/opt/anime_go/backups/.tmp`. Живую БД проверка только читает для сверки, пишет во временную `goanime_restore_test_*` и удаляет её при выходе; порты живого `goanime.service` не занимает, почта smoke выключена. Таблицы «только дополняются» (триггер с функцией `*_append_only`, сейчас `admin_audit_log`) сверяются не с полным живым журналом, а со срезом до метки дампа: рост строк после дампа не ошибка, отсутствие в копии строк, которые в источнике старше дампа, и порча префикса — ошибка (ADR 0083).

Пересечение с бэкапом: `Conflicts=` не используется (остановило бы бэкап). Скрипт ждёт, пока `goanime-backup.service` активен, и берёт общий `flock` (`<tmpdir>/goanime-job.lock`, его же берёт `scripts/backup.sh`, ожидание до часа).

Место: если свободно (минимум из ФС `.tmp` и, если есть, `/var/lib/docker`) меньше, чем размер `media.tar` + трёхкратный размер сжатых архивов + запас на временную БД (не меньше 64 МиБ) + 512 МиБ, запуск пропускается: код 2, пишется `goanime_restore_test_last_skip_timestamp_seconds`, метрика провала не обновляется (ADR 0082). Диск не заполняется. Охрана сработает, когда медиа или занятость диска вырастут.

Метрики: `/var/lib/goanime/restore-test.prom` и копия `/var/lib/node_exporter/textfile/goanime_restore_test.prom` (успех, провал, пропуск из‑за места, длительность, возраст дампа на момент проверки). Алерты — `docs/runbooks/monitoring.md`. Ручной запуск того же unit: `systemctl start goanime-restore-test.service`. Журнал: `journalctl -u goanime-restore-test`. Состояние: `cat /var/lib/goanime/restore-test.prom`.

Без аргумента скрипт сам снимет временную копию в `backups/.tmp` и удалит её после проверки. `RESTORE_SMOKE=0` — без второго процесса `web`.

### Журнал: локально на ПК владельца, 2026-11-05
Тестового сервера нет. БД — контейнер `anime_go-db-1` (PostgreSQL 17, 127.0.0.1:5433). CLI `docker` на ПК сейчас смотрит на другой демон (docker-ce, установлен 2026-11-05 01:16), поэтому `docker compose exec db …` для запуска подменялся локальной прокладкой на клиенты PostgreSQL 18 (`pg_dump`/`pg_restore`/`psql` на 127.0.0.1:5433) — скрипты не менялись.
Результат: 20 таблиц (включая `content_rights`), строки и md5 совпали, версия схемы 16; постеры — 0 в БД, архив OK; видео — 26 файлов, контрольные суммы OK, исходников 1 и HLS 1 (2 профиля) на месте со всеми сегментами; smoke `/readyz` 200, «Найдено: 30»; 13 с — **OK**.

### Журнал: srv177 (lainlinux.ru), 2026-11-10 (Asia/Chita, UTC+9)

Свежая копия командой runbook `cd /opt/anime_go && scripts/backup.sh` (тот же ExecStart, что у `goanime-backup.service`). Живая БД `goanime` не изменялась. Восстановление — в отдельную БД `goanime_restore_drill` в том же контейнере `anime_go-db-1` (PostgreSQL 17, лимит памяти 256 MiB). После сверки scratch-БД удалена (`DROP DATABASE … WITH (FORCE)`); в `\l` остались только `goanime`, `postgres`, `template0`, `template1`. `/readyz` живого приложения после сверки — 200.

| Параметр | Значение |
|---|---|
| Копия | `goanime-20261110T104806Z.dump` (снята 19:48:06 Asia/Chita) |
| Размер дампа | 96581 байт (~95K) |
| sha256 дампа | `34858196e5d1cfa93d5c731c869415ca5c9babf5f601dc164cccc25bc618a583` (`sha256sum -c` дампа, `posters.tar.gz` и `media.tar` — OK) |
| Шифрование файла копии | нет (как в спецификации: `pg_dump -Fc`, только sha256; секреты TOTP в дампе закрыты `APP_TOTP_KEY`, ключ в дамп не входит) |
| Длительность бэкапа | 0,661 с |
| Длительность восстановления (CREATE + roles.sql + pg_restore + гранты Up + сверка до DROP) | 1,819 с |
| Схема | live=24, копия=24 |
| Таблицы public | 27, набор совпал |
| Строки и md5 содержимого | совпали по всем 27 таблицам. Ненулевые: `admin_audit_log` 2, `admin_users` 1, `goose_db_version` 25, `kill_switches` 1; остальные 0 (каталог пуст, публикация выключена) |
| Постеры / видео | ключей в БД 0; архивы на месте, файлов 0, опись media пуста — OK |
| Роли и гранты | после `roles.sql` и GRANT/REVOKE из Up `00006`–`00024` эффективные права `goanime_app`/`goanime_worker` и владельцы таблиц совпали с live; все объекты `public` принадлежат `goanime_migrator`; CONNECT у трёх ролей на scratch — да |
| Память Postgres | 65,91 → пик 71,82 MiB из 256 MiB |
| Хост во время сверки | available 443–460 MiB из 889; swap 184/2047 MiB, без роста |
| Итог | **OK** |

Официальный `scripts/restore-test.sh` на этой копии не запускался как есть: его smoke до правки требовал «Найдено: N» и падал бы на пустом каталоге. Проверки скрипта (sha256, набор таблиц, строки/md5, goose, постеры/видео, DROP только своей БД) повторены вручную на имени `goanime_restore_drill`. Smoke приложения против scratch не поднимали (чтобы не держать второй `bin/web` на 1 vCPU); живой `/readyz` остался 200. В том же PR `restore-test.sh` принимает «Ничего не найдено.».

Формальные показатели утверждены владельцем 2026-12-03: **RPO 24 ч**, **RTO 24 ч**, ответственный за инциденты — владелец проекта (`lainlinux@lainlinux.ru`). Частота, сроки и места хранения — в таблице в начале этого runbook.



## Off-site копия (Timeweb S3, 2026-11-10)

Endpoint: `https://s3.twcstorage.ru`, регион `ru-1`, бакет `<БАКЕТ>`, префикс `goanime/<метка UTC>/`. Файлы на сервере шифруются age (только открытый ключ: `/etc/goanime/backup-age.pub`) и загружаются rclone. Секрет S3 — `/root/goanime-s3.env` (0600). Секретный ключ age **на сервере не хранится**.

Включение: `BACKUP_OFFSITE=1` в `/etc/goanime/backup-offsite.env` (пример — `deploy/server/backup-offsite.env.example`). Таймер `goanime-backup.timer` вызывает тот же `scripts/backup.sh`. Провал выгрузки не удаляет локальные копии (`/opt/anime_go/backups`) и ставит `goanime_backup_offsite_last_failure_timestamp_seconds`. Срок хранения off-site — 30 дней (prune в скрипте). Шифрование и сверка идут во временный каталог `BACKUP_TMPDIR` (по умолчанию `/opt/anime_go/backups/.tmp`, права 0700), не в `/tmp`: на srv177 `/tmp` — tmpfs ~445 МБ, меньше `media.tar`. Ротация локальных копий и подсчёт размера не учитывают `.tmp*`. Порог перехода rclone на multipart при загрузке — `BACKUP_S3_UPLOAD_CUTOFF` (по умолчанию `1G`, одиночный PUT в S3 до 5 GiB), чтобы `media.tar.age` не резался на части с дефолтным cutoff 200Mi.

### Только дозапись: ключ без удаления (ADR 0089)

Зачем: захваченный сервер не должен удалять и перезаписывать копии в S3. Режим включается `BACKUP_OFFSITE_APPEND_ONLY=1` в `/etc/goanime/backup-offsite.env` (по умолчанию `0`). Скрипт тогда не делает prune и не скачивает копию (нужны только `ListBucket` и `PutObject`), сверяет имена и md5 по списку, а сроком хранения управляет lifecycle бакета.

**Настройка в панели Timeweb (делает владелец).**
1. Хранилище S3 → «Пользователи» → «Добавить пользователя»: имя `goanime-backup-writer`, для бакета с копиями — «Нет доступа» → «Создать».
2. Открыть пользователя → «Права доступа» → «Политика» → вставить содержимое `deploy/server/s3-writer-policy.json`, заменив `<БАКЕТ>` на имя бакета (в трёх местах) → «Сохранить».
3. Вкладка «Информация»: S3 Access Key и S3 Secret Key — передать боту только через защищённую форму, не в чат.
4. Бакет → «Настройки» → «Блокировка объектов» → «Изменить» → «Включить блокировку объектов» (включится и версионирование, обратно нельзя). Режим по умолчанию **GOVERNANCE**, срок **14** дней → сохранить.
5. Там же «Жизненный цикл» → «Настроить» → три правила с префиксом `goanime/`: «Удалить объекты» — 30 дней; «Удалить нетекущий» — 1 день; «Прервать незавершённую загрузку» — 2 дня.
6. После переключения сервера на новый ключ: перевыпустить (сменить) старый ключ главного пользователя, если панель это позволяет.

**Переключение на сервере** (после слияния PR и деплоя; бэкап и проверка ключа до этого): в `/root/goanime-s3.env` (0600) подставить ключ записи в `AWS_ACCESS_KEY_ID` / `AWS_SECRET_ACCESS_KEY`; в `backup-offsite.env` — `BACKUP_OFFSITE_APPEND_ONLY=1`; `systemctl start goanime-backup.service`; проверить `journalctl -u goanime-backup` (в журнале «режим только дозапись»), `cat /var/lib/goanime/backup.prom` (`offsite_last_success` свежий, `goanime_backup_offsite_prefixes` > 0).

**Проверка ключа (один раз, до переключения):** новым ключом загрузить маленький файл в `goanime/_selftest/`; `delete`, повторная загрузка того же имени, `put-bucket-lifecycle-configuration`, `put-object-retention` должны вернуть `AccessDenied`; `rclone copy --s3-no-head` и `rclone md5sum` с этим ключом работают. Тестовый объект уйдёт по lifecycle.

**Алерты и сбои.** `GoanimeBackupOffsiteFailed` после включения режима — прежде всего права: смотреть `journalctl -u goanime-backup` на `AccessDenied` (политика слишком узкая или срок блокировки). `GoanimeBackupOffsiteNotExpiring` — в S3 есть префикс старше 35 суток: проверить правила lifecycle в панели (включены ли, префикс `goanime/`), список — главным ключом. Удалить копию раньше срока (например, по обращению об удалении персональных данных) можно только главным ключом с обходом GOVERNANCE (`--bypass-governance-retention`).

**Откат:** вернуть прежний ключ и `BACKUP_OFFSITE_APPEND_ONLY=0`. Версионирование и Object Lock остаются (отключить нельзя), lifecycle и пользователей можно менять.

### Где ключ age и как восстановить из S3

Секретный ключ: `/home/box/.secrets/goanime-backup-age.key` (0600) на box. **Владелец обязан держать офлайн-копию этого файла** (не в git, не на srv177). Без него шифротекст из S3 бесполезен.

На доверенной машине, где есть секретный ключ и реквизиты S3 (не печатать секрет):

```bash
# скачать префикс (с машины, где резолвится s3.twcstorage.ru; с box может понадобиться --resolve / привязка IP)
rclone copy "twc:<БАКЕТ>/goanime/<UTC>/" ./from-s3 --config /etc/goanime/rclone.conf
age -d -i /home/box/.secrets/goanime-backup-age.key -o goanime-<UTC>.manifest.sha256 from-s3/goanime-<UTC>.manifest.sha256.age
age -d -i /home/box/.secrets/goanime-backup-age.key -o goanime-<UTC>.dump from-s3/goanime-<UTC>.dump.age
# то же для posters/media при наличии
sha256sum -c goanime-<UTC>.manifest.sha256
# дальше — как локальное восстановление: pg_restore в ОТДЕЛЬНУЮ БД (не в живую goanime), см. выше
```

Проверка исходящей почты после настройки SMTP: `bin/admin mail-test lainlinux@lainlinux.ru` (письмо тем же `mail.SMTP`, без создания зрителей).

### Журнал: srv177, выгрузка в S3 и восстановление, 2026-11-10 (Asia/Chita, UTC+9)

Снято `scripts/backup.sh` в 20:11:48 (локально + off-site): дамп `goanime-20261110T111148Z.dump` (96581 байт). Шифротекст в `s3://<БАКЕТ>/goanime/20261110T111148Z/` — 110572 байт (8 файлов `.age` + `ciphertext.sha256`). Стена 3,97 с. Метрики: локальный успех 107347 байт, off-site успех 110572 байт, провалов 0. Postgres 42,5→44,1 / 256 MiB; host available 495→475 MiB.

Восстановление с box: скачивание префикса 12,53 с (sha256 шифротекста OK), расшифровка age 0,058 с, манифест plaintext OK. `pg_restore` в `goanime_restore_drill` 1,00 с (полная сверка всех 27 таблиц — повтор  после исправления stdin у psql); схема 24, строки совпали с live (audit 2, admin_users 1, goose_db_version 25, kill_switches 1). Scratch удалена, расшифрованные копии на box и сервере удалены. Живой `/readyz` 200. **OK**.

Endpoint проверен: `https://s3.twcstorage.ru` (TLS `*.s3.twcstorage.ru`, IPv4 217.78.234.145), регион `ru-1`. Бакет при неподписанном GET объекта отдавал тело — переключить в «Приватный» в панели Timeweb (шифротекст без ключа age не читается).
