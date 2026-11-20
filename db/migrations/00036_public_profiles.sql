-- +goose Up
-- Публичные профили зрителей (ADR 0054): opt-in, непрозрачный код, «О себе», аватар.
ALTER TABLE viewer_users
  ADD COLUMN public_id text,
  ADD COLUMN profile_public boolean NOT NULL DEFAULT false,
  ADD COLUMN bio text,
  ADD COLUMN avatar_key text;

ALTER TABLE viewer_users
  ADD CONSTRAINT viewer_users_public_id_format
    CHECK (public_id IS NULL OR public_id ~ '^[0-9a-f]{32}$'),
  ADD CONSTRAINT viewer_users_bio_len
    CHECK (bio IS NULL OR char_length(bio) <= 200),
  ADD CONSTRAINT viewer_users_avatar_key_format
    CHECK (avatar_key IS NULL OR avatar_key ~ '^[0-9a-f]{32}$');

CREATE UNIQUE INDEX viewer_users_public_id_uidx
  ON viewer_users (public_id)
  WHERE public_id IS NOT NULL;

-- Приложение обновляет только эти поля (никнейм уже в 00017). Чтение — через существующий GRANT SELECT.
GRANT UPDATE (public_id, profile_public, bio, avatar_key) ON viewer_users TO goanime_app;

-- +goose Down
DROP INDEX IF EXISTS viewer_users_public_id_uidx;
ALTER TABLE viewer_users
  DROP CONSTRAINT IF EXISTS viewer_users_avatar_key_format,
  DROP CONSTRAINT IF EXISTS viewer_users_bio_len,
  DROP CONSTRAINT IF EXISTS viewer_users_public_id_format;
REVOKE UPDATE (public_id, profile_public, bio, avatar_key) ON viewer_users FROM goanime_app;
ALTER TABLE viewer_users
  DROP COLUMN IF EXISTS avatar_key,
  DROP COLUMN IF EXISTS bio,
  DROP COLUMN IF EXISTS profile_public,
  DROP COLUMN IF EXISTS public_id;
