-- L3, этап 3: подтверждение email и путь к открытой регистрации (docs/adr/0018-viewer-email-confirm.md).
-- Приглашение по-прежнему подтверждает адрес сразу. Открытая регистрация (флаг open_registration,
-- по умолчанию выключен) создаёт аккаунт без email_confirmed_at; письмо со ссылкой — через mail.Sender
-- (dev: outbox). Неподтверждённый зритель входит, но HLS не получает (как в L2).
-- +goose Up
ALTER TABLE viewer_users
  ADD COLUMN email_confirmed_at timestamptz;

-- Уже созданные аккаунты (только по приглашению) считаются подтверждёнными.
UPDATE viewer_users SET email_confirmed_at = created_at WHERE email_confirmed_at IS NULL;

CREATE TABLE viewer_email_confirmations (
  token_hash bytea PRIMARY KEY CHECK (length(token_hash) = 32),
  user_id    bigint NOT NULL REFERENCES viewer_users (id) ON DELETE CASCADE,
  created_at timestamptz NOT NULL DEFAULT now(),
  expires_at timestamptz NOT NULL,
  used_at    timestamptz,
  CHECK (expires_at > created_at)
);
CREATE INDEX viewer_email_confirmations_user_idx ON viewer_email_confirmations (user_id);

REVOKE ALL ON viewer_email_confirmations FROM PUBLIC;
GRANT SELECT, INSERT ON viewer_email_confirmations TO goanime_app;
GRANT UPDATE (used_at) ON viewer_email_confirmations TO goanime_app;
GRANT UPDATE (email_confirmed_at) ON viewer_users TO goanime_app;

-- +goose Down
REVOKE UPDATE (email_confirmed_at) ON viewer_users FROM goanime_app;
DROP TABLE viewer_email_confirmations;
ALTER TABLE viewer_users DROP COLUMN email_confirmed_at;
