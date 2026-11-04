-- L2: аккаунты зрителей по приглашению (docs/adr/0014-viewer-accounts.md).
-- Отдельно от администраторов: свои учётки, сессии и cookie. Приглашение создаёт администратор
-- (админка или bin/admin), письмо со ссылкой подтверждает адрес. Токены приглашения, сброса и сессии
-- хранятся только как sha256 (32 байта). Приложение (goanime_app) удаляет только через CLI-уборку
-- под goanime_migrator; рантайм — SELECT/INSERT и UPDATE перечисленных колонок.
-- +goose Up
CREATE TABLE viewer_users (
  id                  bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  email               text NOT NULL UNIQUE CHECK (length(email) BETWEEN 3 AND 254 AND email = lower(email) AND position('@' IN email) > 1),
  password_hash       text NOT NULL CHECK (password_hash LIKE '$argon2id$%'),
  disabled            boolean NOT NULL DEFAULT false,
  created_at          timestamptz NOT NULL DEFAULT now(),
  password_changed_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE viewer_sessions (
  token_hash   bytea PRIMARY KEY CHECK (length(token_hash) = 32),
  user_id      bigint NOT NULL REFERENCES viewer_users (id) ON DELETE CASCADE,
  created_at   timestamptz NOT NULL DEFAULT now(),
  last_seen_at timestamptz NOT NULL DEFAULT now(),
  expires_at   timestamptz NOT NULL,
  revoked_at   timestamptz,
  CHECK (expires_at > created_at)
);
CREATE INDEX viewer_sessions_user_idx ON viewer_sessions (user_id);

-- Приглашение: одноразовое (used_at), ограничено сроком, привязано к адресу; отзывается администратором.
CREATE TABLE viewer_invites (
  id         bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  email      text NOT NULL CHECK (length(email) BETWEEN 3 AND 254 AND email = lower(email) AND position('@' IN email) > 1),
  token_hash bytea NOT NULL UNIQUE CHECK (length(token_hash) = 32),
  created_by bigint REFERENCES admin_users (id) ON DELETE SET NULL,
  created_at timestamptz NOT NULL DEFAULT now(),
  expires_at timestamptz NOT NULL,
  used_at    timestamptz,
  revoked_at timestamptz,
  user_id    bigint REFERENCES viewer_users (id) ON DELETE SET NULL,
  CHECK (expires_at > created_at),
  CHECK (user_id IS NULL OR used_at IS NOT NULL)
);
CREATE INDEX viewer_invites_email_idx ON viewer_invites (email);

-- Сброс пароля: одноразовый токен с коротким сроком.
CREATE TABLE viewer_password_resets (
  token_hash bytea PRIMARY KEY CHECK (length(token_hash) = 32),
  user_id    bigint NOT NULL REFERENCES viewer_users (id) ON DELETE CASCADE,
  created_at timestamptz NOT NULL DEFAULT now(),
  expires_at timestamptz NOT NULL,
  used_at    timestamptz,
  CHECK (expires_at > created_at)
);
CREATE INDEX viewer_password_resets_user_idx ON viewer_password_resets (user_id);

REVOKE ALL ON viewer_users, viewer_sessions, viewer_invites, viewer_password_resets FROM PUBLIC;
GRANT SELECT, INSERT ON viewer_users TO goanime_app;
GRANT UPDATE (password_hash, password_changed_at, disabled) ON viewer_users TO goanime_app;
GRANT SELECT, INSERT ON viewer_sessions TO goanime_app;
GRANT UPDATE (last_seen_at, revoked_at) ON viewer_sessions TO goanime_app;
GRANT SELECT, INSERT ON viewer_invites TO goanime_app;
GRANT UPDATE (used_at, revoked_at, user_id) ON viewer_invites TO goanime_app;
GRANT SELECT, INSERT ON viewer_password_resets TO goanime_app;
GRANT UPDATE (used_at) ON viewer_password_resets TO goanime_app;

-- +goose Down
DROP TABLE viewer_password_resets;
DROP TABLE viewer_invites;
DROP TABLE viewer_sessions;
DROP TABLE viewer_users;
