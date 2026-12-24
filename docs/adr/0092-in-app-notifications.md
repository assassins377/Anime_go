# ADR 0092: Уведомления на сайте (колокольчик и /account/notifications)

- **Статус:** принято
- **Дата:** 2026-12-24
- **Уровень:** L4 (флаг `in_app_notifications`, исключение — ADR 0093)

## Контекст

Рассылка писем о новых сериях (ADR 0052) доставляет уведомления только зрителям с подтверждённой почтой, не отказавшимся от писем, и зависит от SMTP. Зрителям нужен быстрый список новых серий прямо на сайте — колокольчик в шапке со счётчиком непрочитанных и страница `/account/notifications`, работающие без JavaScript.

## Решение

1. **Схема БД (`00048_in_app_notifications.sql`):**
   - Таблица `viewer_notifications` (`id`, `user_id` FK `ON DELETE CASCADE`, `kind` `CHECK (kind IN ('episode_published'))`, `anime_id` FK `ON DELETE CASCADE`, `episode_id` FK `ON DELETE CASCADE`, `dedupe_key` `UNIQUE`, `read_at`, `created_at`).
   - Отдельная колонка `inapp_enqueued_at` в `episode_notification_releases` с частичным индексом по `inapp_enqueued_at IS NULL`, чтобы выключенная почтовая рассылка не блокировала постановку уведомлений на сайте.
   - Минимальные права для `goanime_app`: `SELECT, INSERT` и `UPDATE (read_at)` на `viewer_notifications`, `UPDATE (inapp_enqueued_at)` на `episode_notification_releases`; `DELETE` и правка остальных колонок запрещены.
2. **Постановка и идемпотентность:**
   - `manage.Service.OnEpisodePublished` подключается, если включён любой из флагов `episode_notifications` или `in_app_notifications`.
   - Воркер `notify.Service.FanoutInAppDue` создаёт уведомления всем незаблокированным подписчикам тайтла независимо от подтверждения почты и отказа от писем, при тех же проверках публикации и прав `WW` (`stream`).
   - Уникальный `dedupe_key` (`ep:<viewer_id>:<episode_id>`) с `ON CONFLICT (dedupe_key) DO NOTHING` исключает дубликаты.
3. **Интерфейс и маршруты:**
   - Колокольчик в шапке (`.header-end`, на мобильном — пункт в меню и блок в `/account`) виден только вошедшим зрителям при флаге `in_app_notifications`; бейдж ограничивается `99+`.
   - `GET /account/notifications` — постраничный список (по 20, `Cache-Control: no-store`), безопасный рендер через `templ` без произвольного HTML, подсветка непрочитанных, ссылки на тайтл/серию.
   - `POST /account/notifications/{id}/read` и `POST /account/notifications/read-all` — обычные HTML-формы с `noStore`, `sameOrigin`, `csrf`, лимитом частоты и строгой областью `user_id = сессия`.
   - Маршрут отписки от писем `/account/notifications/unsubscribe` не затрагивается.
4. **Самообслуживание и сроки хранения:**
   - `ExportViewerData` включает раздел `in_app_notifications` и его счётчик в `totals`.
   - Удаление аккаунта удаляет уведомления каскадом (`ON DELETE CASCADE`).
   - В `retention.Kinds` добавлена категория `read_notifications`: прочитанные уведомления старше `RETENTION_NOTIFICATION_READ_DAYS` (по умолчанию 90 суток) удаляются ночным обслуживанием пакетами; непрочитанные не трогаются.

## Последствия

- Уведомления на сайте работают автономно от почты и JavaScript.
- Откат без миграции: выставить `in_app_notifications.default: false` — колокольчик и маршруты скрываются, таблица остаётся нетронутой.
