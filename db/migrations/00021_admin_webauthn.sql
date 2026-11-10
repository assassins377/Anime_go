-- L3, этап 6: ключи доступа (WebAuthn/passkey) администратора как второй фактор наравне с TOTP
-- (docs/adr/0023-admin-passkeys.md). TOTP остаётся обязательным резервом: ключ можно добавить только
-- из повышенной сессии с повторным кодом TOTP, вход по ключу возможен только при включённом TOTP.
-- Номер 00021: 00020 занят веткой обратной связи (PR #2). Если она вливается позже — см. ADR 0023, «Порядок».
-- +goose Up
-- Идентификатор пользователя для WebAuthn (user.id): случайные 16 байт, не имя и не id учётки.
ALTER TABLE admin_users ADD COLUMN webauthn_handle bytea NOT NULL
  DEFAULT decode(replace(gen_random_uuid()::text, '-', ''), 'hex') CHECK (length(webauthn_handle) = 16);
CREATE UNIQUE INDEX admin_users_webauthn_handle_key ON admin_users (webauthn_handle);

-- Зарегистрированные ключи: только то, что нужно для проверки подписи. Без аттестационных
-- сертификатов и сырых ответов браузера.
CREATE TABLE admin_webauthn_credentials (
  id               bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  user_id          bigint NOT NULL REFERENCES admin_users (id) ON DELETE CASCADE,
  credential_id    bytea NOT NULL UNIQUE CHECK (length(credential_id) BETWEEN 16 AND 1023),
  public_key       bytea NOT NULL CHECK (length(public_key) BETWEEN 32 AND 2048),
  sign_count       bigint NOT NULL DEFAULT 0 CHECK (sign_count BETWEEN 0 AND 4294967295),
  backup_eligible  boolean NOT NULL,
  backup_state     boolean NOT NULL,
  attestation_fmt  text NOT NULL DEFAULT 'none' CHECK (length(attestation_fmt) <= 32),
  transports       text NOT NULL DEFAULT '' CHECK (length(transports) <= 128),
  aaguid           bytea CHECK (aaguid IS NULL OR length(aaguid) = 16),
  name             text NOT NULL CHECK (length(name) BETWEEN 1 AND 64),
  created_at       timestamptz NOT NULL DEFAULT now(),
  last_used_at     timestamptz
);
CREATE INDEX admin_webauthn_credentials_user_idx ON admin_webauthn_credentials (user_id, id);

-- Одноразовые вызовы (challenge): один действующий на сессию и назначение, срок — минуты.
-- Потребление — DELETE … RETURNING (атомарно: повтор и параллельная попытка получают 0 строк).
CREATE TABLE admin_webauthn_challenges (
  session_hash  bytea NOT NULL CHECK (length(session_hash) = 32),
  purpose       text NOT NULL CHECK (purpose IN ('login', 'register')),
  user_id       bigint NOT NULL REFERENCES admin_users (id) ON DELETE CASCADE,
  data          bytea NOT NULL CHECK (length(data) <= 8192),
  expires_at    timestamptz NOT NULL,
  PRIMARY KEY (session_hash, purpose)
);
CREATE INDEX admin_webauthn_challenges_exp_idx ON admin_webauthn_challenges (expires_at);

REVOKE ALL ON admin_webauthn_credentials, admin_webauthn_challenges FROM PUBLIC;
REVOKE ALL ON SEQUENCE admin_webauthn_credentials_id_seq FROM PUBLIC;
GRANT SELECT, INSERT, DELETE ON admin_webauthn_credentials TO goanime_app;
GRANT UPDATE (sign_count, backup_state, last_used_at) ON admin_webauthn_credentials TO goanime_app;
GRANT SELECT, INSERT, DELETE ON admin_webauthn_challenges TO goanime_app;
GRANT UPDATE (user_id, data, expires_at) ON admin_webauthn_challenges TO goanime_app;

-- +goose Down
DROP TABLE admin_webauthn_challenges;
DROP TABLE admin_webauthn_credentials;
ALTER TABLE admin_users DROP COLUMN webauthn_handle;
