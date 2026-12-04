# Мониторинг и нагрузочный прогон (ADR 0024)

## Пробы
- `curl -s -o /dev/null -w '%{http_code}' http://127.0.0.1:8081/livez` → 200: процесс жив (БД не проверяется).
- `/readyz` → 200 или 503 `db unavailable` (PostgreSQL не ответил за 2 с). Используется `scripts/smoke.sh` при деплое.

## Метрики
1. В `/opt/anime_go/.env`: `APP_METRICS_ADDR=127.0.0.1:9101` (только loopback IP; иное — сервис не стартует). `systemctl restart goanime`. На srv177 этот адрес включается вместе с почтовыми алертами.
2. На сервере: `curl -s http://127.0.0.1:9101/metrics | grep -E 'goanime_(ready|http_requests_total|db_pool_acquired|media_queue)'`.
3. Снаружи порт недоступен: listener на loopback; в Caddyfile **не** добавлять `reverse_proxy 127.0.0.1:9101` и маршрут `/metrics`. Удалённый просмотр — только `ssh -L 9101:127.0.0.1:9101 iron-179`.
4. Prometheus (если будет поставлен на том же сервере): пример — `deploy/monitoring/prometheus.yml` (job `goanime`, `127.0.0.1:9101`, 30 с, `rule_files: /etc/prometheus/rules/goanime.yml`). Правила `deploy/monitoring/alerts.yml` ставит `install.sh` при каждом деплое, если есть каталог `/etc/prometheus/rules` и `promtool`: `promtool check rules` → установка (только при изменении) → `systemctl reload prometheus`; иначе — сообщение «Prometheus не установлен», деплой не падает (ADR 0028). Правила проверены `promtool check rules` и модульными тестами `promtool test rules deploy/monitoring/alerts_test.yml` (CI). На srv177 ставятся `deploy/server/install-monitoring.sh`: Prometheus `127.0.0.1:9090` (хранение 7 дней / 256 МиБ), Alertmanager `127.0.0.1:9093` (письмо на lainlinux@lainlinux.ru, пароль в `/etc/prometheus/smtp.password`), node_exporter `127.0.0.1:9100` (textfile `/var/lib/node_exporter/textfile`). Наружу порты не публиковать и в Caddy не проксировать.
5. Бэкап (ADR 0028): в `/opt/anime_go/.env` — `APP_BACKUP_STATUS_FILE=/var/lib/goanime/backup.prom` (каталог создаёт `install.sh`), `systemctl restart goanime`. `scripts/backup.sh` (читает тот же `.env`) после успешной копии пишет время и размер, при провале — время провала. Проверка: `curl -s http://127.0.0.1:9101/metrics | grep goanime_backup`.
6. GeoIP (ADR 0022): `scripts/update-geoip.sh` пишет `/var/lib/goanime/geoip.prom` и копию в `/var/lib/node_exporter/textfile/goanime_geoip.prom`. Проверка: `curl -s http://127.0.0.1:9100/metrics | grep goanime_geoip`. Алерты устаревания (> 45 суток) и провала.
7. Restore-test (ADR 0078, уточнение ADR 0082): `scripts/run-restore-test.sh` пишет `/var/lib/goanime/restore-test.prom` и копию в `/var/lib/node_exporter/textfile/goanime_restore_test.prom`. Проверка: `curl -s http://127.0.0.1:9100/metrics | grep goanime_restore_test`. Алерты провала, пропуска из‑за места (`GoanimeRestoreTestDiskSkip`) и отсутствия успеха > 8 суток. Тестовое письмо при добавлении правил не отправлять.

| Алерт | Что делать |
|---|---|
| GoanimeDown / NotReady | `systemctl status goanime`, `journalctl -u goanime -n 100`; `docker ps` — контейнер PostgreSQL; `/readyz` |
| GoanimeHigh5xx | журнал за 10 мин, последний деплой → откат (`deploy-test-server.md`) |
| GoanimeSlowPages | пул (`goanime_db_pool_*`), `scripts/db/explain-catalog.sql`, лимитер, CPU |
| GoanimeDBPoolExhausted | долгие запросы `pg_stat_activity`; размер пула `pool_max_conns` в URL |
| GoanimeMediaQueueLag / StuckLease / Failures | `systemctl status goanime-media-worker`, `MEDIA_PROCESSING`, `/admin/media` (повтор/отмена) |
| GoanimeDiskPressure | `df -h / /opt/anime_go/media`; отключить загрузки `MEDIA_UPLOADS` (bin/admin); критический порог 10% |
| GoanimeRootFilesystemLow | `df -h /`; свободно < 2 ГиБ 15 мин (предупреждение, ADR 0082). Проверить бэкапы (`du -sh /opt/anime_go/backups`), логи, не стартовать крупные задачи; при росте media — расширение диска |
| GoanimeBackupStale / BackupFailed | `ls -lt /opt/anime_go/backups`, `journalctl -u goanime-backup`, вручную `cd /opt/anime_go && scripts/backup.sh`; таймер `goanime-backup.timer` (03:15 Якутск) |
| GoanimeBackupOffsiteFailed / OffsiteStale | `journalctl -u goanime-backup`, наличие `/root/goanime-s3.env` и `/etc/goanime/backup-age.pub`, `rclone lsf twc:…/goanime/` (секрет не печатать) |
| GoanimeBackupOffsiteNotExpiring | в S3 есть префикс старше 35 суток (режим «только дозапись», ADR 0089): lifecycle бакета не работает — проверить правила в панели (префикс `goanime/`, 30 / 1 / 2 суток), см. `docs/runbooks/backup-restore.md` |
| GoanimeBackupStatusDown / StatusAbsent | нет `APP_BACKUP_STATUS_FILE` в `.env`, нет файла (бэкап ещё не делался) или он испорчен: `cat /var/lib/goanime/backup.prom` |
| GoanimeGeoIPUpdateFailed / UpdateStale | `journalctl -u goanime-geoip`, `ls -l /opt/anime_go/geoip/`, `bin/admin geoip-check /opt/anime_go/geoip/dbip-country-lite.mmdb 8.8.8.8=US 77.88.8.8=RU`; вручную `systemctl start goanime-geoip.service`; таймер 3-го числа 05:15 Якутск; метрика `cat /var/lib/goanime/geoip.prom` или `curl -s http://127.0.0.1:9100/metrics | grep goanime_geoip` |
| GoanimeAvatarPendingStale | в очереди `/admin/avatars` заявки старше 7 суток (ADR 0079); разобрать вручную, заявки сами не истекают; метрика `goanime_avatar_pending_old` на 127.0.0.1:9101/metrics |
| GoanimeRetentionPurgeStale | очистка по срокам не запускалась > 3 суток (ADR 0085): `systemctl status goanime-maintenance.timer`, `journalctl -u goanime-maintenance -n 80` (строка «сроки хранения: удалено …»), вручную: `cd /opt/anime_go && set -a; . ./.env.migrate; set +a; bin/admin retention-purge --dry-run`; метрики `goanime_retention_last_run_timestamp_seconds`, `goanime_retention_last_deleted{kind}` |
| GoanimeInactiveWarningFailed | письма-предупреждения о неактивности не ушли после всех попыток (ADR 0086), такие учётки не удаляются: `journalctl -u goanime -g 'предупреждения о неактивности'`, настройки почты (`APP_MAIL`, SMTP); после исправления — повторная постановка (раздел «Неактивные аккаунты») |
| GoanimeRestoreTestFailed / RestoreTestStale / RestoreTestDiskSkip | `journalctl -u goanime-restore-test`, `ls -lt /opt/anime_go/backups`, `df -h / /opt/anime_go/backups /var/lib/docker`; DiskSkip — нехватка места (код 2, не провал проверки); вручную `systemctl start goanime-restore-test.service` только если места достаточно; таймер воскресенье 05:30 Якутск/Чита; метрика `cat /var/lib/goanime/restore-test.prom` или `curl -s http://127.0.0.1:9100/metrics | grep goanime_restore_test` |


## Очистка по срокам хранения (ADR 0085)
Ночью (04:30 Asia/Yakutsk, `goanime-maintenance.timer`) обёртка вызывает `retention-purge` и `avatars-gc`. Сроки задаются в `goanime-maintenance.service` (`RETENTION_*`, значения по умолчанию — в `.env.example` и `/privacy`); переопределение — `systemctl edit goanime-maintenance` (и правка текста `/privacy`).
Проверка без удаления (вывод — только счётчики):
```
cd /opt/anime_go && set -a; . ./.env.migrate; set +a
bin/admin retention-purge --dry-run       # к удалению по категориям, первый проход
APP_AVATAR_UPLOAD_DIR=/opt/anime_go/media/uploads/avatars bin/admin avatars-gc --dry-run
```
Неактивные аккаунты зрителей (ADR 0086): та же команда считает `inactive_accounts` (к удалению) и `inactive_warnings` (письма к постановке, не больше `RETENTION_INACTIVE_WARN_LIMIT`). Письма отправляет `goanime` (нужна почта); очередь — таблица `inactive_account_warnings` (состояния queued/sending/sent/failed/cancelled). Повторная постановка неотправленных после исправления почты (под ролью-мигратором; задание удаляется, следующей ночью ставится новое):
```
-- только счётчики, адреса не выводить
SELECT state, count(*) FROM inactive_account_warnings GROUP BY 1;
DELETE FROM inactive_account_warnings WHERE state = 'failed';
```
Персонал (`admin_users`), заблокированные учётки и учётки с запретом входа не удаляются; вход зрителя сбрасывает предупреждение.
Реальный запуск вручную — `systemctl start goanime-maintenance.service` (под пользователем `goanime`, с `ReadWritePaths`). Итог: `journalctl -u goanime-maintenance -n 40` и запись `retention.purge` в `/admin/audit`. Удаление необратимо (только из бэкапа). Открытые обращения, жалобы и апелляции, санкции и журнал действий не удаляются.

## Локальный нагрузочный прогон
Только изолированный локальный экземпляр с seed (не сервер, не реальные данные):
```
make css && go run ./cmd/migrate up && go run ./cmd/migrate seed        # тестовая БД
APP_ENV=dev APP_ADDR=127.0.0.1:18081 APP_METRICS_ADDR=127.0.0.1:19101 APP_RATE_RPS=0 go run ./cmd/web &
go run ./cmd/loadsmoke -base http://127.0.0.1:18081 -c 16 -d 15s -n 20000 -out /tmp/load.json
```
`APP_RATE_RPS=0` — иначе лимит частоты каталога (верно) отвечает 429 одному IP. Цель вне loopback отклоняется, пределы: c ≤ 32, d ≤ 60 с, n ≤ 20000.

### Замер 2026-11-08 (код ветки l3-stage7-ops, синтетика)
Окружение: общий box, 8 vCPU Intel Xeon, 15 ГБ RAM, PostgreSQL 17 в Docker на той же машине, seed (≈ десятки тайтлов), без Caddy/TLS, без админки и HLS; клиент на той же машине. 8 путей по кругу: `/`, `/catalog`, `/catalog?sort=year`, `/search?q=вож`, `/genres`, `/anime/frieren`, `/anime/frieren/episodes/1`, `/livez`; прогрев 2 с; остановка по n=20000.

| c | запросов | ошибок / не-2xx | RPS | p50 | p95 | p99 | max |
|---|---|---|---|---|---|---|---|
| 4 | 20000 | 0 / 0 | 6720 | 0,6 мс | 1,1 мс | 1,3 мс | 6,0 мс |
| 16 | 20000 | 0 / 0 | 10880 | 1,4 мс | 3,1 мс | 3,8 мс | 10,6 мс |

Пул после прогона: 8/8 соединений, 49033 из 105179 получений ждали (суммарно 8,8 с) — при c=16 пул (по умолчанию 8 = число CPU) узкое место раньше CPU. Это не ёмкость сервера и не число зрителей: требуется прогон на сервере (профили 13.2, HLS отдельно) — **не выполнен**.

## Самообслуживание аккаунта (ADR 0087)
- Выгрузка (`POST /account/export`) и удаление (`/account/delete`) — флаг `account_self_service`; откат: `default: false` в `config/flags.yaml` и перезапуск, данные не меняются. Журнал: действия `viewer.data_export`, `viewer.self_delete` (исполнитель `viewer:self`), `viewer.delete` (`cli:<пользователь>`) — без адресов; смотреть счётчиками, без личных данных: `SELECT action, count(*) FROM admin_audit_log WHERE action LIKE 'viewer.%delete' OR action = 'viewer.data_export' GROUP BY 1;`
- Запрос на удаление от человека, который не может сам (потерян пароль, действует санкция): сверить, что письмо пришло с адреса аккаунта, затем `bin/admin viewer-delete <адрес>` (мигратор; адрес в вывод и журнал не попадает; комментарии остаются без привязки; файл аватара удалит `avatars-gc`). Санкции не мешают — решает персонал.
- Жалоба «выгрузка не скачивается»: 429 — лимит (1 в час, `Retry-After: 3600`); 401 — неверный пароль; выгрузка не пишет в рабочие таблицы, кроме записи журнала и счётчика лимита.
