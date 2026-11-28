-- +goose Up
-- Премодерация аватаров зрителей (ADR 0076): новый файл ждёт одобрения персонала.
-- viewer_users.avatar_key по-прежнему — ОДОБРЕННЫЙ аватар: его видят все (профиль, настройки). Поэтому все
-- существующие аватары остаются одобренными без UPDATE: столбец не меняется, публичные запросы читают только его.
-- avatar_pending_key — файл на проверке (лежит в pending/ каталога аватаров, публично не отдаётся);
-- avatar_reject_reason/avatar_rejected_at — причина последнего отклонения, видна только владельцу аккаунта.
ALTER TABLE viewer_users
  ADD COLUMN avatar_pending_key text,
  ADD COLUMN avatar_pending_at timestamptz,
  ADD COLUMN avatar_reject_reason text,
  ADD COLUMN avatar_rejected_at timestamptz;

ALTER TABLE viewer_users
  ADD CONSTRAINT viewer_users_avatar_pending_format
    CHECK (avatar_pending_key IS NULL OR avatar_pending_key ~ '^[0-9a-f]{32}$'),
  ADD CONSTRAINT viewer_users_avatar_pending_pair
    CHECK ((avatar_pending_key IS NULL) = (avatar_pending_at IS NULL)),
  ADD CONSTRAINT viewer_users_avatar_reject_pair
    CHECK ((avatar_reject_reason IS NULL) = (avatar_rejected_at IS NULL)),
  ADD CONSTRAINT viewer_users_avatar_reject_len
    CHECK (avatar_reject_reason IS NULL OR char_length(avatar_reject_reason) BETWEEN 1 AND 300);

-- Очередь модерации: самые старые заявки первыми.
CREATE INDEX viewer_users_avatar_pending_idx
  ON viewer_users (avatar_pending_at, id) WHERE avatar_pending_key IS NOT NULL;

GRANT UPDATE (avatar_pending_key, avatar_pending_at, avatar_reject_reason, avatar_rejected_at) ON viewer_users TO goanime_app;

-- +goose Down
REVOKE UPDATE (avatar_pending_key, avatar_pending_at, avatar_reject_reason, avatar_rejected_at) ON viewer_users FROM goanime_app;
DROP INDEX IF EXISTS viewer_users_avatar_pending_idx;
ALTER TABLE viewer_users
  DROP CONSTRAINT IF EXISTS viewer_users_avatar_reject_len,
  DROP CONSTRAINT IF EXISTS viewer_users_avatar_reject_pair,
  DROP CONSTRAINT IF EXISTS viewer_users_avatar_pending_pair,
  DROP CONSTRAINT IF EXISTS viewer_users_avatar_pending_format;
ALTER TABLE viewer_users
  DROP COLUMN IF EXISTS avatar_rejected_at,
  DROP COLUMN IF EXISTS avatar_reject_reason,
  DROP COLUMN IF EXISTS avatar_pending_at,
  DROP COLUMN IF EXISTS avatar_pending_key;
