# ADR 0028: адреса в журнале, выключатель публикации в БД, алерты и метрика бэкапа (L3, O2–O4)

Статус: принят, 2026-11-09. Миграция `00024_publication_switch_db.sql`. Основа — ветка `l3-o1-passkey-moderator` (PR #11). Закрывает O2–O4 из `docs/acceptance/L3.md`.

## O2 — адрес получателя в журнале
**Проблема.** `viewer.Service.send` писал `err` отправителя; SMTP-ошибка оборачивала ответ сервера (`550 5.1.1 <адрес>: …`) — адрес зрителя попадал в журнал (15 дней, ADR 0009).

**Решение (две линии).**
1. `internal/mail`: каждая ошибка отправки — `*mail.SendError{Stage, Code, Msg}`: этап (`connect`, `starttls`, `auth`, `mail`, `rcpt`, `data`, `quit`, `outbox`), код ответа SMTP и текст, из которого удалены адреса получателя и отправителя и всё похожее на email. Исходная ошибка не раскрывается (нет `Unwrap`), поэтому адрес не выходит и через `%+v`/`errors.As`. Ошибка авторизации уже была без деталей.
2. `internal/logsafe`: журнал процесса (`slog` и пакет `log`) в `cmd/web` и `cmd/media-worker` — текстовый обработчик, который в сообщении и всех значениях (строки, ошибки, `Stringer`, группы, `With`, прочее после форматирования) заменяет похожее на email на `[email]`; журнал Echo — через тот же фильтр. `viewer.send` дополнительно очищает текст ошибки сам (для любого `mail.Sender`).

**Допущения.** Адрес не заменяется хешем или номером: для разбора достаточно вида письма (`kind`) и кода SMTP; номер приглашения/зрителя есть в журнале аудита. Фильтр ловит и `user@host` в строках подключения — это желательно. Формат журнала меняется на `time=… level=… msg=…` (`journalctl -u goanime | grep "admin login"` работает как раньше). `bin/admin` печатает адреса оператору в терминал (`invite`, `viewers`) — это вывод команды, не журнал службы.

## O3 — выключатель публикации обходится ручным SQL
**Решение.** Таблица `kill_switches` (строка `publication`) и триггеры владельца схемы:
- `publication_guard` (BEFORE INSERT/UPDATE OF status на `anime` и `episodes`): перевод в `published` при `enabled = false` — ошибка `HPP01` для любой роли, включая мигратора и суперпользователя; нет строки — запрет (fail-closed). Снятие, удаление и правка опубликованного не запрещаются. `manage` переводит `HPP01` в `ErrPublishOff` (то же сообщение в админке).
- `kill_switches`: `goanime_app` — только `SELECT`; строки не удаляются и не добавляются (триггер `HPP02`, CHECK имени); переключает `bin/admin publication on|off|status` под мигратором — сразу, без перезапуска. Каждое переключение — `kill_switch.publication_on|off` в `admin_audit_log` (автор — `cli:<пользователь>` из `goanime.actor` транзакции или `sql:<session_user>`).
- `publication_audit` (AFTER): каждая смена статуса публикации **не** из приложения (`current_user` ≠ `goanime_app`) — `sql.anime_publish|unpublish`, `sql.episode_publish|unpublish` с `session_user`/`current_user`. Приложение пишет журнал само (`manage`), дубля нет.
- `APP_PUBLICATION` остаётся: публикация возможна, только если включены оба.

**Остаточный риск (полной гарантии в БД нет).** Владелец схемы (`goanime_migrator`) и суперпользователь могут `ALTER TABLE … DISABLE TRIGGER`, удалить триггер или функцию, а суперпользователь — `session_replication_role = replica`; журнал аудита тоже защищён триггером владельца. Вынести триггеры из-под владельца нельзя без отдельной роли-владельца схемы, которой не пользуются миграции. Смягчение: мигратор используется только `bin/admin`/`bin/migrate` и хранится в `.env.migrate` (root, 0600); рекомендуется `log_statement = 'ddl'` в PostgreSQL (не включено — решение владельца). `TestPublicationSwitchResidual` проверяет, что риск именно такой (рантайм-роль DDL не может).

**Допущения.** Вставки опубликованного под мигратором (`seed` в dev/CI) тоже пишутся в журнал как `sql.*_publish` — это ожидаемо. Отдельного выключателя в БД для просмотра/обработки нет: `APP_PLAYBACK` и `MEDIA_*` действуют на процессы, а не на данные.

## O4 — алерты не подключены, метрики бэкапа нет
**Решение.**
- `deploy/monitoring/alerts.yml` — правила подключены: `install.sh` при каждом деплое, если есть `/etc/prometheus/rules` и `promtool`, проверяет `promtool check rules`, ставит `/etc/prometheus/rules/goanime.yml` (только при изменении) и делает `systemctl reload prometheus`; иначе — сообщение, деплой не падает. Пример scrape — `deploy/monitoring/prometheus.yml`. `deploy.sh` выкладывает `deploy/monitoring`.
- Проверка: `promtool check rules`, модульные тесты `promtool test rules deploy/monitoring/alerts_test.yml` (бэкап, падение, диск), `promtool check config --syntax-only`; тест `TestAlertRulesPromtool`, в CI — шаг установки promtool 3.16.0 с проверкой sha256 и `REQUIRE_PROMTOOL=1`.
- Метрика бэкапа: `scripts/backup.sh` пишет атомарно (0644) textfile Prometheus `BACKUP_STATUS_FILE` (по умолчанию `APP_BACKUP_STATUS_FILE` из `.env`): `goanime_backup_last_success_timestamp_seconds`, `…_last_failure_timestamp_seconds`, `…_last_size_bytes`. Приложение (`APP_BACKUP_STATUS_FILE`, абсолютный путь) при scrape loopback-листенера читает не больше 8 КБ и только известные числа (локальные и off-site) (метки, чужие строки, отрицательные/нечисловые значения, время из будущего — файл отвергается); `goanime_backup_status_up`. Каталог `/var/lib/goanime` (root:goanime 0750) создаёт `install.sh`; доступа к `backups/` у приложения по-прежнему нет. Формат совместим с textfile-коллектором node_exporter.
- Алерты: `GoanimeBackupStale` (нет успеха > 2 суток, 1 ч), `GoanimeBackupFailed` (провал позже успеха), `GoanimeBackupStatusDown` (файл не читается, 1 ч), `GoanimeBackupStatusAbsent` (метрика не публикуется при живом приложении, 1 ч).

**Дополнено 2026-11-10.** `goanime-backup.timer` (03:15 Якутск) запускает `scripts/backup.sh`; в `docker-compose.yml` PostgreSQL пишет DDL в журнал (`log_statement=ddl`) — видно отключение триггера выключателя публикации.

**Дополнено 2026-11-10 (off-site копия и почтовые алерты).** Владелец выбрал бакет Timeweb S3 (`s3://<БАКЕТ>`, endpoint `https://s3.twcstorage.ru`, регион `ru-1`). После успешной локальной копии `scripts/backup.sh` при `BACKUP_OFFSITE=1` шифрует дамп, архивы постеров/видео и манифест sha256 открытым ключом age (только публичная часть на сервере: `/etc/goanime/backup-age.pub`) и загружает в `s3://…/goanime/<UTC>/` через rclone (`env_auth`, секрет в `/root/goanime-s3.env` 0600, в конфиге rclone секрета нет). Сверяет размер и sha256 шифротекста. Провал выгрузки не удаляет локальные копии, пишет `goanime_backup_offsite_last_failure_timestamp_seconds` и завершает скрипт с кодом ≠ 0. Успех — `…_offsite_last_success_timestamp_seconds` и размер шифротекста. Ротация off-site: 30 дней (`BACKUP_OFFSITE_KEEP_DAYS`, prune префиксов в скрипте). Секретный ключ age живёт только на доверенной машине (`/home/box/.secrets/goanime-backup-age.key`); владелец обязан хранить офлайн-копию — без неё off-site копии не расшифровать.

**Дополнено 2026-11-26 (временные файлы off-site на диске).** 2026-11-25 `goanime-backup.service` снял локальную копию, но сверка выгрузки упала: `write /tmp/goanime-offsite-check-…/…media.tar.age: no space left on device`. На srv177 `/tmp` — tmpfs ~445 МБ (ещё и `PrivateTmp=true`), а `media.tar` уже ~340 МБ; шифротекст и повторно скачанная копия для сверки не помещаются. `scripts/backup.sh` пишет staging в `BACKUP_TMPDIR` (по умолчанию `<каталог копий>/.tmp`, 0700, на диске под `/opt/anime_go/backups`; unit задаёт тот же путь). Ротация и размер копии смотрят только файлы `goanime-*` в корне каталога копий и не трогают `.tmp*`. `PrivateTmp=true` сохранён: мелкие случайные файлы по-прежнему в изолированном `/tmp`. `install.sh` обновляет unit при выкладке и делает `daemon-reload`.


Метрики читает приложение (и, если есть, textfile-коллектор node_exporter). Алерты `GoanimeBackupOffsiteFailed` и `GoanimeBackupOffsiteStale` (> 2 суток при ненулевом успехе).

Почта сайта: `APP_MAIL=smtp`, `APP_SMTP_ADDR=smtp.timeweb.ru:465` (неявный TLS, как в клиенте приложения), From/контакт `lainlinux@lainlinux.ru`, пароль SMTP только в `/root/goanime-smtp.env` (0600, EnvironmentFile юнита). Проверка: `bin/admin mail-test <адрес>` (тот же `mail.SMTP`, без зрителей и БД).

Prometheus + Alertmanager + node_exporter на сервере: только 127.0.0.1, хранение 7 дней / 256 МиБ, scrape 30 с. Alertmanager шлёт письма на тот же ящик через `smtp.timeweb.ru:587` STARTTLS, пароль из `/etc/prometheus/smtp.password` (не в yaml). Ставит `deploy/server/install-monitoring.sh`.

**Остаточный риск (ключи S3).** Выданный ключ бакета может удалять объекты (это нужно скрипту ротации). Timeweb умеет дополнительных пользователей с политикой на префикс; отдельного «только запись без DeleteObject» ключа мы не используем, потому что prune удаляет старые префиксы. Смягчение: ротация только своих префиксов `goanime/<UTC>/`; если отказаться от prune в скрипте и оставить только lifecycle в панели, можно выдать ключ без `s3:DeleteObject`. Ключ и rclone-конфиг — root 0600/0640, в git не входят. **Дополнено 2026-12-04:** риск закрывается ключом без удаления, версионированием, Object Lock и lifecycle — [ADR 0089](0089-s3-append-only-backups.md) (на момент записи на сервере лежит ключ главного пользователя).

**Остаточный риск (публичное чтение бакета).** При проверке 2026-11-10 неподписанный GET объекта возвращал тело файла (и path-style, и virtual-hosted), хотя ACL бакета содержал только FULL_CONTROL владельца, без AllUsers, и `PutBucketAcl private` это не изменил. Листинг бакета без подписи — 403. Похоже на тип «публичный бакет» в панели Timeweb, а не на обычный canned ACL. **Владельцу нужно в панели Timeweb переключить бакет в «Приватный».** Пока это не сделано, любой, кто угадает ключ объекта, скачает шифротекст (имена и размеры префиксов тоже видны по прямому URL). Содержимое без секретного ключа age не читается; незашифрованные объекты в этот бакет не кладём.

**Не сделано.** Канал оповещений кроме почты не выбран. DKIM для `lainlinux.ru` на момент сверки не был опубликован — включать в панели почты Timeweb.

## Последствия
- O2, O3 — исправлено; O3 — с остаточным риском выше. O4 — правила и метрика есть, сбор на сервере не развёрнут.
