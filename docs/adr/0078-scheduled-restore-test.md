# ADR 0078. Плановая проверка восстановления и алерты

- Дата: 2026-11-28
- Статус: принято (решение владельца — закрыть пробел D10 ревизии приёмки L3).
  Сверка журналов «только дополняются» уточнена в [ADR 0083](0083-restore-test-append-only-cutoff.md); место на диске и пропуск — в [ADR 0082](0082-disk-backup-retention-alerts.md).

## Контекст

`scripts/restore-test.sh` проверяет локальную копию во временной БД, не трогая живую, и уже умеет убирать за собой файлы и БД, выключать почту у smoke (PR #61/#59) и класть крупные файлы в `RESTORE_TMPDIR` / `BACKUP_TMPDIR`. На srv177 проверка запускалась только вручную. На диске ~73% из 14 ГБ, комплект копии ~0,36 ГБ; распаковка `media.tar` для проверки требует сопоставимого места.

## Решение

- Unit `goanime-restore-test.service` (oneshot) и таймер `goanime-restore-test.timer`: каждое воскресенье в 05:30 Asia/Yakutsk (это же Asia/Chita, UTC+9), `RandomizedDelaySec=10min`, `Persistent=true`. Сдвиг после ежедневного бэкапа (03:15 + до 10 мин) и обслуживания (04:30 + до 15 мин).
- Пользователь, `Nice=10`, `IOSchedulingClass=idle`, `PrivateTmp`, `ReadWritePaths` — как у `goanime-backup.service` (процесс от root). Почтовые и S3-секреты в unit не подключаются.
- Точка входа `scripts/run-restore-test.sh`: берёт самый новый локальный `goanime-*.dump` (метка UTC в имени), вызывает `restore-test.sh` с аргументом (новую копию не снимает). Временные файлы — `/opt/anime_go/backups/.tmp`. Живую БД и порты живого сервиса не занимает.
- Пересечение с бэкапом: не `Conflicts=` (это остановило бы бэкап); ожидание `systemctl is-active goanime-backup.service` и общий `flock` на `goanime-job.lock` (его же берёт `scripts/backup.sh`, ожидание до часа).
- Место: если свободно меньше, чем распаковка архивов + запас на временную БД + 512 МиБ, проверка не стартует, пишется метрика провала, диск не заполняется.
- Метрики `/var/lib/goanime/restore-test.prom` и копия в textfile node_exporter: время успеха, время провала, длительность, возраст проверенного дампа на момент проверки. Приложение на `:9101` их не отдаёт (как GeoIP).
- Алерты (предупреждение, без тестового письма): `GoanimeRestoreTestFailed` (провал новее успеха), `GoanimeRestoreTestStale` (нет успеха дольше 8 суток; нулевой успех не палит).

## Последствия

После выкладки `install.sh` включает таймер. Первый запуск — ближайшее воскресенье 05:30 (при `Persistent=true` пропущенный слот догоняется после загрузки). Пока метрики успеха нет, алерт устаревания не срабатывает: после выкладки имеет смысл один раз запустить `systemctl start goanime-restore-test.service` вручную. Живой каталог и порты 8081/9101 проверка не занимает.

Сверка таблиц с триггером `*_append_only` — до метки дампа, не против полного живого журнала ([ADR 0083](0083-restore-test-append-only-cutoff.md)).

## Проверки

- `TestRestoreTestUnits`, `TestRestoreTestUnitsAnalyze`, `TestDeployShipsRunRestoreTest`, `TestRestoreTestAppendOnlyCutoff`.
- `TestRunRestoreTestPicksNewestDump`, `TestRunRestoreTestFailureMetric`, `TestRunRestoreTestSkipsWhenDiskLow`, `TestRunRestoreTestNoDump`, `TestRunRestoreTestLockWaitsForBackup`.
- `promtool test rules deploy/monitoring/alerts_restore_test.yml`.
