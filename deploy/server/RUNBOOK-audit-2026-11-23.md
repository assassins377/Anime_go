# Runbook: исправления аудита безопасности 2026-11-23 (srv177, lainlinux.ru)

Отчёт аудита: С1–С4, Н1–Н8. Решения и проверки — ADR 0069, 0070 (приложение, PR app) и ADR 0071 (сервер, PR infra).
**Начинать только после слова владельца «Сливай».** Всё ниже — от root на srv177 (`ssh srv177`) или с box
из checkout репозитория. Секреты не печатать (`.env*`, `/root/*.env`, ключи) — команды ниже их не выводят.

Порядок: 0 подготовка → 1 бэкап → 2 приложение → 3 Caddy → 4 предпроверка песочницы → 5 инфраструктура
(unit, Caddyfile, сокет, владельцы) → 6 SSH и fail2ban → 7 обновление ОС и перезагрузка → 8 итоговая проверка.
У каждого шага — откат. Шаги 2–5 по 1–2 мин простоя максимум (рестарт приложения/Caddy), шаг 7 — ~1–2 мин.

## 0. Подготовка (box)

- В `~/.ssh/config` блоку `Host srv177` добавить `IdentitiesOnly yes` (после шага 6 `MaxAuthTries 3`: клиент,
  перебирающий ключи агента, может не дойти до нужного).
- Держать открытой **отдельную** root-сессию `ssh srv177` на всё время работ (страховка от блокировки).
- Снимок состояния «до» (ничего не меняет):
  ```
  ssh srv177 'caddy version; systemctl is-enabled goanime goanime-media-worker caddy docker ssh \
    goanime-backup.timer goanime-maintenance.timer goanime-geoip.timer; \
    systemctl is-active goanime caddy docker; systemd-analyze security goanime | tail -1; \
    ss -ltnp | grep -E ":(2019|8081|443|80|22|10050) "; ls /var/lib/caddy/.local/share/caddy/certificates/*/'
  ```

## 1. Бэкап

```
ssh srv177 'cd /opt/anime_go && scripts/backup.sh && ls -lt backups | head -5'
ssh srv177 'tar czf /root/pre-audit-etc-$(date +%F).tgz /etc/caddy /etc/systemd/system/goanime*.service \
  /etc/systemd/system/caddy.service.d /etc/ssh/sshd_config /etc/ssh/sshd_config.d /etc/apt/sources.list.d \
  /etc/apt/apt.conf.d && chmod 600 /root/pre-audit-etc-*.tgz'
```
Сертификаты Caddy (`/var/lib/caddy`) не трогаются ни одним шагом. Откат: не требуется.

## 2. Приложение (PR app: Н6, Н7, Н8 + `bin/admin webp-selftest`)

1. Слить PR app в `main` (CI зелёный; без `--admin`). На box: `git checkout main && git pull`.
2. Деплой: `PUBLIC_URL=https://lainlinux.ru deploy/server/deploy.sh srv177` (с теми же `SMOKE_SLUG/SMOKE_Q`,
   что и в прошлые деплои: на srv177 в каталоге `test-title-1`, не `frieren`). Миграция 00041 применяется сама.
3. Проверка:
   - `ssh srv177 /opt/anime_go/bin/admin webp-selftest` → `webp-selftest: ok`;
   - `curl -s -o /dev/null -w '%{http_code}\n' -X POST -H 'Origin: https://evil.example' https://lainlinux.ru/lang` → `403`;
   - выбор языка в браузере (телефон) работает.
   - Модератор: удаление тайтла/серии требует passkey (флаг `admin_action_passkey_confirm`); модератор без
     passkey удалить не сможет — сообщение то же, что для админ-действий.

**Откат:** install.sh сам откатывает комплект при провале проверок. Вручную — `git revert` merge-коммита, деплой.
Миграция 00041 только расширяет CHECK; её `down` не нужен (старый код новые значения не пишет).

## 3. Caddy из официального репозитория (С3)

Скрипт из ветки infra (до её слияния; на шаге 5 он же придёт с релизом):
```
scp deploy/server/caddy-upgrade.sh srv177:/root/
ssh srv177 bash /root/caddy-upgrade.sh
```
Скрипт: проверяет здоровье ДО → ключ Cloudsmith с проверкой отпечатка `65760C51EDEA2017CEA2CA15155B6D79CA56EA34`
→ `apt-get install caddy` с `--force-confold` (наш `/etc/caddy/Caddyfile` остаётся) → restart → `caddy validate`
и `https://lainlinux.ru/livez` через локальный Caddy. Провал → автоматический откат на прошлую версию пакета.
Добавляет источник Caddy в unattended-upgrades (`/etc/apt/apt.conf.d/52goanime-caddy-unattended`;
не нужно — `CADDY_AUTO_UPDATE=0`). Текущий Caddyfile проверен на 2.6.2 и 2.11.9 (validate OK).

Проверка: `caddy version` → v2.11.x; `curl -sI https://lainlinux.ru | head -1`; сертификат тот же
(`echo | openssl s_client -connect lainlinux.ru:443 -servername lainlinux.ru 2>/dev/null | openssl x509 -noout -dates`).

**Откат:** `ssh srv177 bash /root/caddy-upgrade.sh --rollback` (версия из `/var/lib/goanime/caddy-prev-version`,
репозиторий и настройка unattended-upgrades удаляются).

## 4. Предпроверка песочницы goanime.service (С1) — сайт не трогается

```
scp deploy/server/verify-hardening.sh deploy/server/goanime.service srv177:/root/hardening-check/   # mkdir заранее
ssh srv177 bash /root/hardening-check/verify-hardening.sh /root/hardening-check/goanime.service
```
Ожидается `ПЕСОЧНИЦА OK`: `webp-selftest: ok` под теми же ограничениями (MemoryDenyWriteExecute, SystemCallFilter,
…), `bin/web` на 127.0.0.1:18081 (без админки и рассылок) отвечает 200 на `/livez /readyz / /catalog /genres`,
в журнале нет `operation not permitted`/`SIGSYS`. Печатается пик памяти — должен быть далеко от `MemoryMax=512M`.
**Провал → шаг 5 не делать**, прислать вывод; ослабить нужное свойство в unit (ADR 0071) и повторить.
Откат: не нужен (временные unit в /run удаляются скриптом).

## 5. Инфраструктура (PR infra: С1, С2, Н1, Н2, Н5)

1. Слить PR infra, `git pull`, деплой той же командой, что в шаге 2. install.sh ставит:
   - `goanime.service` с песочницей (С1), рестарт приложения;
   - Caddyfile: admin API на `unix//run/caddy/admin.sock` (С2), HSTS `includeSubDomains` (Н2), лимит 3 МБ для
     `POST /account/profile/avatar` (Н1);
   - drop-in `/etc/systemd/system/caddy.service.d/10-admin-socket.conf` (`RuntimeDirectory=caddy`, 0750).
     Первый раз `systemctl reload caddy` не найдёт сокет → install.sh делает `restart caddy` (~1 с простоя);
   - файлы релиза root:root (Н5: архив собирается с `--owner=0`, распаковка `--no-same-owner`, install.sh `chown`).
2. Разовая правка владельцев старых снимков (до этого деплоя файлы были uid 1000):
   ```
   ssh srv177 'cd /opt/anime_go && chown -R root:root .prev .current 2>/dev/null; \
     find bin web config scripts deploy docker-compose.yml RELEASE .prev .current ! -user root | head'
   ```
   Пусто — OK. `media/`, `.env*`, `backups/` не трогать (владельцы у них свои).
3. Проверка:
   ```
   ssh srv177 'systemd-analyze security goanime | tail -1'          # было 8.3 → ожидается ≈1.4 OK (офлайн-оценка файла)
   ssh srv177 'ss -ltnp | grep -c ":2019 "; ls -ld /run/caddy; ls -l /run/caddy/admin.sock'  # 0; drwxr-x--- caddy
   ssh srv177 'sudo -u goanime curl -s --unix-socket /run/caddy/admin.sock http://x/config/ ; echo rc=$?'  # отказ
   ssh srv177 'systemctl reload caddy && echo reload-ok'                # reload через сокет работает
   curl -sI https://lainlinux.ru | grep -i strict                       # max-age=31536000; includeSubDomains
   ```
   Загрузка аватара 1,5–2 МБ в профиле проходит; загрузка постера в админке — тоже (WebP под песочницей).
   `journalctl -u goanime --since -10min | grep -iE 'not permitted|SIGSYS'` — пусто.

**Откат:** провал проверок деплоя → install.sh откатывает unit и Caddyfile автоматически (Caddy — restart).
Вручную: `git revert` merge-коммита PR infra и деплой; drop-in сокета можно оставить (старому Caddyfile не мешает)
или удалить: `rm /etc/systemd/system/caddy.service.d/10-admin-socket.conf && systemctl daemon-reload && systemctl restart caddy`.
Разово быстрее (без деплоя): `cp -a /opt/anime_go/.prev/infra/goanime.service /etc/systemd/system/ &&
systemctl daemon-reload && systemctl restart goanime`.

## 6. SSH и fail2ban (Н4)

Файлы придут с релизом шага 5 (`/opt/anime_go/deploy/server/`).
```
ssh srv177 bash /opt/anime_go/deploy/server/harden-ssh.sh apply
```
Скрипт: есть ли ключи в `/root/.ssh/authorized_keys` → drop-in `/etc/ssh/sshd_config.d/01-goanime-hardening.conf`
→ `sshd -t` → `sshd -T` (действующие: вход только по ключу, `PermitRootLogin prohibit-password`, `MaxAuthTries 3`,
`X11Forwarding no`) → **автооткат через 10 мин** (`systemd-run`) → `systemctl reload ssh`.
Затем **из новой сессии** (старую не закрывать): `ssh srv177 bash /opt/anime_go/deploy/server/harden-ssh.sh confirm`.
Не вошли за 10 мин — drop-in снимется сам.

fail2ban (после confirm): `ssh srv177 bash /opt/anime_go/deploy/server/harden-ssh.sh fail2ban` — пакет, jail
`/etc/fail2ban/jail.d/goanime-sshd.local` (sshd, journald, nftables, 5 попыток за 10 мин → бан 1 ч, повторно — дольше),
`fail2ban-client -t`, `status sshd`. Свой постоянный IP (если есть) — добавить в `ignoreip` на сервере.

**Откат:** `harden-ssh.sh revert`; fail2ban — `systemctl disable --now fail2ban && rm /etc/fail2ban/jail.d/goanime-sshd.local`;
разбанить: `fail2ban-client set sshd unbanip <IP>`. Аварийно (нет SSH) — консоль VNC Timeweb, те же команды.

## 7. Обновление ОС и перезагрузка (С4)

Пред-проверки:
```
ssh srv177 'df -h / /boot | tail -2; free -m | head -2; apt list --upgradable 2>/dev/null | tail -n +2; \
  for u in goanime goanime-media-worker caddy docker ssh fail2ban goanime-backup.timer goanime-maintenance.timer \
  goanime-geoip.timer; do printf "%s %s\n" "$u" "$(systemctl is-enabled $u 2>&1)"; done; \
  docker inspect -f "{{.HostConfig.RestartPolicy.Name}}" anime_go-db-1'
```
Всё `enabled` (media-worker — если включён раньше), restart policy `unless-stopped`, на `/` и `/boot` есть место.
Не `enabled` — `systemctl enable <unit>` до перезагрузки.

```
ssh srv177 'DEBIAN_FRONTEND=noninteractive apt-get update -qq && apt-get -y -o Dpkg::Options::=--force-confold full-upgrade'
ssh srv177 'test -f /var/run/reboot-required && cat /var/run/reboot-required.pkgs; systemctl reboot'
```
Подождать 1–2 мин, `ssh srv177 'uname -r; uptime; systemctl --failed --no-legend'`.

Пост-проверки: `systemctl is-active goanime caddy docker ssh fail2ban` — все active; `curl -fsS https://lainlinux.ru/readyz`;
`/opt/anime_go/scripts/smoke.sh http://127.0.0.1:8081` (с теми же SMOKE_* что при деплое); `ls /var/run/reboot-required` — нет файла.

По желанию владельца (отчёт, С4): `/etc/apt/apt.conf.d/52goanime-reboot` с
`Unattended-Upgrade::Automatic-Reboot "true"; Unattended-Upgrade::Automatic-Reboot-Time "05:00";` (время — сервера).

**Откат:** ядро — в меню GRUB (консоль Timeweb) выбрать прежнее `7.0.0-43`; пакеты обычно не откатывают
(при поломке конкретного — `apt-get install <пакет>=<версия>` из `/var/log/apt/history.log`).

## 8. Итоговая проверка

- `ssh srv177 bash /opt/anime_go/deploy/server/harden-ssh.sh status`; `systemd-analyze security goanime | tail -1`;
  `caddy version`; `ss -ltnp` — нет `:2019`; `apt list --upgradable` — пусто; нет `/var/run/reboot-required`.
- Снаружи: `scripts/smoke.sh https://lainlinux.ru`; заголовки `curl -sI https://lainlinux.ru` (HSTS с includeSubDomains,
  без `Server`); `POST /lang` с чужим Origin → 403, с телефона язык переключается.
- Админка: вход, загрузка постера (WebP), модератор — удаление с passkey; аватар до 2 МБ в профиле.
- `journalctl -p warning --since today -u goanime -u caddy -u ssh -u fail2ban` — без новых ошибок.
- Записать итог в `docs/STATUS.md` (дата, версии Caddy/ядра, exposure).

## Не входит (решение владельца)

- **Н3, агент Zabbix 5.0.3rc1 на 0.0.0.0:10050** — в этот набор не включён. Варианты: если мониторинг Timeweb не нужен —
  `systemctl disable --now zabbix-agent && apt-get purge zabbix-agent` и убрать правило ufw для 10050; иначе —
  поддерживаемая версия (6.0/7.0 LTS) из репозитория Zabbix и `Server=`/ufw только для адресов Timeweb.
- HSTS `preload` — см. ADR 0071 (почти необратимо; не нужен до публичного запуска).
