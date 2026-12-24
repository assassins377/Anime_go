-- +goose Up
-- Уведомления прямо на сайте (колокольчик в шапке и список /account/notifications, ADR 0092, флаг in_app_notifications).
-- Отдельная отметка inapp_enqueued_at на episode_notification_releases, чтобы выключенные письма не блокировали
-- уведомления на сайте. Удаление аккаунта — каскадом (ON DELETE CASCADE).

ALTER TABLE episode_notification_releases ADD COLUMN inapp_enqueued_at timestamptz;
CREATE INDEX episode_notification_releases_inapp_due_idx
  ON episode_notification_releases (visible_at) WHERE inapp_enqueued_at IS NULL;

CREATE TABLE viewer_notifications (
  id         bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  user_id    bigint NOT NULL REFERENCES viewer_users (id) ON DELETE CASCADE,
  kind       text NOT NULL CHECK (kind IN ('episode_published')),
  anime_id   bigint NOT NULL REFERENCES anime (id) ON DELETE CASCADE,
  episode_id bigint REFERENCES episodes (id) ON DELETE CASCADE,
  dedupe_key text NOT NULL UNIQUE,
  read_at    timestamptz,
  created_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX viewer_notifications_user_created_idx
  ON viewer_notifications (user_id, created_at DESC, id DESC);
CREATE INDEX viewer_notifications_user_unread_idx
  ON viewer_notifications (user_id) WHERE read_at IS NULL;
CREATE INDEX viewer_notifications_read_at_idx
  ON viewer_notifications (read_at) WHERE read_at IS NOT NULL;

REVOKE ALL ON viewer_notifications FROM PUBLIC;
GRANT SELECT, INSERT ON viewer_notifications TO goanime_app;
GRANT UPDATE (read_at) ON viewer_notifications TO goanime_app;
GRANT UPDATE (inapp_enqueued_at) ON episode_notification_releases TO goanime_app;

-- +goose Down
DROP TABLE IF EXISTS viewer_notifications;
DROP INDEX IF EXISTS episode_notification_releases_inapp_due_idx;
ALTER TABLE episode_notification_releases DROP COLUMN IF EXISTS inapp_enqueued_at;
