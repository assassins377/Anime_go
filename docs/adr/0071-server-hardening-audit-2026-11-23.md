# ADR 0071: усиление сервера по итогам проверки безопасности 2026-11-23

Статус: принято, 2026-11-23 (решение владельца: исправить все находки отчёта). Флаг не нужен — меняется
только конфигурация сервера; поведение сайта для посетителей не меняется. Код приложения — ADR 0069, 0070.
Порядок выкладки и откат каждого шага — `deploy/server/RUNBOOK-audit-2026-11-23.md`.

## Решения

### С1. Песочница `goanime.service`

К прежним `NoNewPrivileges`, `ProtectSystem=strict`, `ProtectHome`, `PrivateTmp`, `ReadOnlyPaths`/`ReadWritePaths`
добавлены свойства, как у `goanime-media-worker.service`: пустой `CapabilityBoundingSet`, `PrivateDevices`,
`ProtectKernel*`, `ProtectControlGroups`, `ProtectClock`, `ProtectHostname`, `ProtectProc=invisible`,
`RestrictNamespaces`, `RestrictRealtime`, `RestrictSUIDSGID`, `LockPersonality`, `MemoryDenyWriteExecute`,
`SystemCallFilter=@system-service ~@privileged` (EPERM), `RestrictAddressFamilies=AF_INET AF_INET6 AF_UNIX`,
`RemoveIPC`, `KeyringMode=private`, `InaccessiblePaths=-/run/caddy`, `MemoryHigh=384M`, `MemoryMax=512M`,
`TasksMax=128`. Оценка `systemd-analyze security --offline` файла: 8.3 EXPOSED → 1.4 OK.

Не включены: `IPAddressDeny` (приложение ходит на внешний SMTP), `PrivateUsers` (выигрыш мал при пустом
наборе capabilities, связка с `SupplementaryGroups=goanime-media` на сервере не проверялась), `ProcSubset=pid`
(Go читает `/proc/sys/net/core/somaxconn`).

`MemoryDenyWriteExecute`: WebP-кодировщик (`gen2brain/webp` → `gen2brain/vpx` v0.2.1) — чистый Go с ассемблером,
без JIT/wazero, страниц W+X не создаёт. Для проверки на сервере добавлена команда `bin/admin webp-selftest`
(PR app): кодирует PNG 600×900 тем же `poster.Process`, что и загрузка постера.

Проверка на box (2026-11-23; systemd как PID 1 на box нет, поэтому — эквивалентная обвязка): запускалка
ставит `PR_SET_NO_NEW_PRIVS`, `PR_SET_MDWE` (запрет W+X, как `MemoryDenyWriteExecute`) и seccomp-фильтр
«@system-service без @privileged» (376 вызовов, остальное — EPERM; `socket` только AF_INET/AF_INET6/AF_UNIX),
затем `exec` бинарника, собранного как в `deploy.sh` (`CGO_ENABLED=0 -trimpath`, Go 1.26.11):
- контроль: `mmap(RWX)` и `mprotect(RW→RX)` — отказ, `socket(AF_NETLINK)` — отказ, `AF_INET` — можно;
- `bin/admin webp-selftest` → `webp-selftest: ok (4560 байт, 600x900)`;
- `bin/web` (`Seccomp: 2`, `NoNewPrivs: 1`) с PostgreSQL 17 и схемой 41: `/livez /readyz /age / /catalog
  /search /genres /static/app.css` — 200, в журнале нет отказов.
- `systemd-analyze verify` (systemd 257) — без неизвестных ключей.
На сервере то же самое с настоящим systemd делает `deploy/server/verify-hardening.sh` ДО установки unit:
временные unit в `/run/systemd/system` с теми же строками `[Service]` (webp-selftest и `bin/web` на
127.0.0.1:18081 без админки и рассылок). Если unit всё же не стартует после деплоя — smoke провалится и
install.sh откатит комплект вместе с прежним unit.

### С2. Admin API Caddy

`admin unix//run/caddy/admin.sock` в глобальном блоке Caddyfile вместо TCP на loopback (туда мог подключиться
любой локальный процесс, включая приложение, и переписать конфигурацию). Каталог `/run/caddy` создаёт systemd
(drop-in `caddy-admin-socket.conf` → `caddy.service.d/10-admin-socket.conf`: `RuntimeDirectory=caddy`, 0750,
владелец caddy) — доступ только у caddy и root; у `goanime.service` ещё и `InaccessiblePaths=-/run/caddy`.
Admin не выключен совсем (`admin off`): иначе `systemctl reload caddy` перестал бы работать и деплой делал бы
полный restart. `caddy reload --config …` (ExecReload пакета) берёт адрес из Caddyfile и работает через сокет.
Проверено на Caddy 2.6.2 и 2.11.9: validate, reload через сокет без `--address`, TCP-порт закрыт, чужой
пользователь к сокету не подключается. Переход TCP→сокет одним reload невозможен (новый адрес ещё не слушает) —
install.sh уже делает `restart`, если reload не удался; так же при откате.

### С3. Caddy из официального репозитория

`deploy/server/caddy-upgrade.sh`: репозиторий Cloudsmith (`deb [signed-by=…] …/caddy/stable/deb/debian any-version
main`), ключ проверяется по отпечатку `65760C51EDEA2017CEA2CA15155B6D79CA56EA34` до установки, `--force-confold`
(наш Caddyfile), проверка `/livez` через локальный Caddy, автооткат на прежнюю версию пакета. Источник
`origin=cloudsmith/caddy/stable` добавляется в unattended-upgrades (иначе Caddy снова отстанет;
`CADDY_AUTO_UPDATE=0` — выключить). Выкладка — вручную по runbook, не из deploy.sh: это смена пакета ОС.

### Н1, Н2. Caddyfile

- `POST /account/profile/avatar` — `request_body max_size 3MB` (приложение принимает 2 МБ + 64 КБ формы;
  раньше Caddy резал на 1 МБ, и аватар 1–2 МБ давал ошибку). Тест сверяет лимит с `avatar.MaxBytes`.
- HSTS `max-age=31536000; includeSubDomains`. Поддомены: только `www` (редирект на HTTPS), почта — MX Timeweb
  (HSTS на SMTP не действует). `preload` не ставится: включение в список браузеров почти необратимо
  (исключение — месяцы, до выхода новых версий браузеров) и навсегда требует HTTPS от всех будущих поддоменов;
  до публичного запуска выгоды нет. Решение — за владельцем, отдельным ADR.

### Н4. SSH и fail2ban

Drop-in `01-goanime-hardening.conf`: вход только по ключу (как и сейчас), `PermitRootLogin prohibit-password`
(в основном `sshd_config` — `yes`; Include стоит раньше, первое значение выигрывает), `MaxAuthTries 3`,
`X11Forwarding no`. `harden-ssh.sh apply` проверяет ключи root, `sshd -t`, действующие значения `sshd -T`,
взводит автооткат через 10 минут (`systemd-run`) и только потом `reload ssh`; `confirm` из новой сессии снимает
автооткат. fail2ban: jail `sshd` (journald, nftables, 5 попыток за 10 мин, бан 1 ч с ростом до недели),
`fail2ban-client -t` перед запуском. Проверено на box: OpenSSH 10.0 (`sshd -t`, `sshd -T` с конфигом как на
srv177), fail2ban 1.1.0 (`-t` OK), сценарий apply/confirm/revert с поддельным systemctl.

### Н5. Владельцы файлов релиза

Архив собирается `tar --owner=0 --group=0 --numeric-owner`, распаковывается `--no-same-owner`, install.sh
(от root) делает `chown -R root:root` для файлов комплекта. Совет «rsync --chown» не подходит: rsync передаёт
только архив, файлы создаёт `tar` на сервере. Старые снимки `.prev/.current` — разовый `chown` по runbook.

### С4, Н3

Обновление ОС и перезагрузка — шаг runbook с проверками до/после (службы `enabled`, restart policy БД).
Агент Zabbix (Н3) — решение владельца, в runbook описаны варианты; конфигурация не меняется.

## Последствия

- Тесты: `internal/deploytest/hardening_test.go` (свойства unit, admin-сокет, HSTS, лимит аватара),
  `TestInstallCaddyAdminSocketDropin`; shellcheck (R10) для новых скриптов.
- Новое в выкладке: первый деплой с этим Caddyfile перезапускает Caddy (~1 с); при `MemoryMax` процесс,
  превысивший 512 МБ, будет убит и перезапущен (пик сейчас ~110 МБ) — следить по метрикам и журналу.
- Caddyfile теперь зависит от drop-in: без `/run/caddy` Caddy не сможет открыть admin-сокет и не запустится
  (`caddy validate` при этом проходит). install.sh ставит drop-in до `daemon-reload` и перезапуска Caddy;
  при ручной установке Caddyfile — ставить и drop-in.
