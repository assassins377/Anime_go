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
- Метрика бэкапа: `scripts/backup.sh` пишет атомарно (0644) textfile Prometheus `BACKUP_STATUS_FILE` (по умолчанию `APP_BACKUP_STATUS_FILE` из `.env`): `goanime_backup_last_success_timestamp_seconds`, `…_last_failure_timestamp_seconds`, `…_last_size_bytes`. Приложение (`APP_BACKUP_STATUS_FILE`, абсолютный путь) при scrape loopback-листенера читает не больше 4 КБ и только эти три числа (метки, чужие строки, отрицательные/нечисловые значения, время из будущего — файл отвергается); `goanime_backup_status_up`. Каталог `/var/lib/goanime` (root:goanime 0750) создаёт `install.sh`; доступа к `backups/` у приложения по-прежнему нет. Формат совместим с textfile-коллектором node_exporter.
- Алерты: `GoanimeBackupStale` (нет успеха > 2 суток, 1 ч), `GoanimeBackupFailed` (провал позже успеха), `GoanimeBackupStatusDown` (файл не читается, 1 ч), `GoanimeBackupStatusAbsent` (метрика не публикуется при живом приложении, 1 ч).

**Дополнено 2026-11-10.** `goanime-backup.timer` (03:15 Якутск) запускает `scripts/backup.sh`; в `docker-compose.yml` PostgreSQL пишет DDL в журнал (`log_statement=ddl`) — видно отключение триггера выключателя публикации.

**Не сделано (решение владельца).** Prometheus/Alertmanager на сервере не установлены и канал оповещений не выбран; выгрузки копий во внешнее хранилище нет.

## Последствия
- O2, O3 — исправлено; O3 — с остаточным риском выше. O4 — правила и метрика есть, сбор на сервере не развёрнут.
