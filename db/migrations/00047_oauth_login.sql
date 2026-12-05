-- +goose Up
-- Вход зрителей через Google, Яндекс ID и VK ID (ADR 0090, флаг oauth_login).
-- password_set = false — аккаунт создан через провайдера: пароль случайный, вход по паролю закрыт,
-- пока зритель не задаст пароль по ссылке сброса.
ALTER TABLE viewer_users ADD COLUMN password_set boolean NOT NULL DEFAULT true;
GRANT UPDATE (password_set) ON viewer_users TO goanime_app;

-- Привязанные внешние аккаунты: один на провайдера у зрителя, один зритель на (провайдер, subject).
CREATE TABLE viewer_oauth_identities (
  id            bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  user_id       bigint NOT NULL REFERENCES viewer_users (id) ON DELETE CASCADE,
  provider      text   NOT NULL CHECK (provider IN ('google', 'yandex', 'vk')),
  subject       text   NOT NULL CHECK (length(subject) BETWEEN 1 AND 255),
  email         text   CHECK (email IS NULL OR length(email) <= 254),
  created_at    timestamptz NOT NULL DEFAULT now(),
  last_login_at timestamptz,
  UNIQUE (provider, subject),
  UNIQUE (user_id, provider)
);

-- Одноразовое состояние авторизации: ключ — sha256(state), привязка к cookie браузера (binding_hash),
-- PKCE verifier и nonce. Срок 10 минут; гасится DELETE … RETURNING (повтор state невозможен).
CREATE TABLE oauth_states (
  state_hash    bytea PRIMARY KEY CHECK (length(state_hash) = 32),
  binding_hash  bytea NOT NULL CHECK (length(binding_hash) = 32),
  provider      text  NOT NULL CHECK (provider IN ('google', 'yandex', 'vk')),
  purpose       text  NOT NULL CHECK (purpose IN ('login', 'link')),
  user_id       bigint REFERENCES viewer_users (id) ON DELETE CASCADE,
  session_hash  bytea CHECK (session_hash IS NULL OR length(session_hash) = 32),
  code_verifier text  NOT NULL CHECK (length(code_verifier) BETWEEN 43 AND 128),
  nonce         text  NOT NULL CHECK (length(nonce) BETWEEN 22 AND 128),
  next          text  NOT NULL DEFAULT '' CHECK (length(next) <= 512),
  invite_hash   bytea CHECK (invite_hash IS NULL OR length(invite_hash) = 32),
  created_at    timestamptz NOT NULL DEFAULT now(),
  expires_at    timestamptz NOT NULL,
  CHECK (purpose = 'login' OR (user_id IS NOT NULL AND session_hash IS NOT NULL))
);
CREATE INDEX oauth_states_expires_idx ON oauth_states (expires_at);

-- Незавершённая регистрация через провайдера (до согласия 18+): 15 минут, одноразовая.
CREATE TABLE oauth_pending_signups (
  token_hash     bytea PRIMARY KEY CHECK (length(token_hash) = 32),
  provider       text  NOT NULL CHECK (provider IN ('google', 'yandex', 'vk')),
  subject        text  NOT NULL CHECK (length(subject) BETWEEN 1 AND 255),
  email          text  NOT NULL CHECK (length(email) BETWEEN 3 AND 254),
  email_verified boolean NOT NULL,
  invite_hash    bytea CHECK (invite_hash IS NULL OR length(invite_hash) = 32),
  next           text  NOT NULL DEFAULT '' CHECK (length(next) <= 512),
  created_at     timestamptz NOT NULL DEFAULT now(),
  expires_at     timestamptz NOT NULL
);
CREATE INDEX oauth_pending_expires_idx ON oauth_pending_signups (expires_at);

REVOKE ALL ON viewer_oauth_identities, oauth_states, oauth_pending_signups FROM PUBLIC;
GRANT SELECT, INSERT, DELETE ON viewer_oauth_identities TO goanime_app;
GRANT UPDATE (last_login_at, email) ON viewer_oauth_identities TO goanime_app;
GRANT SELECT, INSERT, DELETE ON oauth_states, oauth_pending_signups TO goanime_app;

-- +goose Down
DROP TABLE oauth_pending_signups;
DROP TABLE oauth_states;
DROP TABLE viewer_oauth_identities;
REVOKE UPDATE (password_set) ON viewer_users FROM goanime_app;
ALTER TABLE viewer_users DROP COLUMN password_set;
