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

## Проверка
`curl -I https://hentaiplus.com.ru/` → 303 на `/age`; `/readyz` → 200.
Логи: `journalctl -u goanime -f`, `journalctl -u caddy`.

## Первичная настройка (уже сделана)
swap 2 ГБ; `ufw allow 22,80,443/tcp && ufw enable`; `apt install docker.io docker-compose-v2 caddy`;
`useradd -r goanime`; `.env` со случайным паролем (`openssl rand -hex 24`); deploy.sh; `bin/migrate --force seed` (только тестовый сервер).

## Постеры (только тестовый сервер)
`/opt/anime_go/media/posters/<slug>.webp` — обложки с AniList (поиск по idMal, проверка года), webp шириной 480.
Скачать/обновить: `scp deploy/server/fetch-posters.sh iron-179:/tmp/ && ssh iron-179 bash /tmp/fetch-posters.sh && ssh iron-179 systemctl restart goanime`.
Приложение читает список при старте (`APP_POSTERS_DIR`); нет файла — SVG-заглушка. Отдаёт Caddy (`/media/posters/*`, кэш сутки). В git не хранятся.
