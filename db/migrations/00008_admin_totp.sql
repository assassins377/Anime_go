-- L2, этап 2: TOTP для администратора (docs/adr/0006-admin-totp.md).
-- Секрет хранится зашифрованным (AES-256-GCM, ключ APP_TOTP_KEY вне БД); коды восстановления — sha256.
-- Существующие учётки получают totp_secret = NULL: при следующем входе — обязательная настройка.
-- +goose Up
ALTER TABLE admin_users
  ADD COLUMN totp_secret     bytea CHECK (totp_secret IS NULL OR length(totp_secret) BETWEEN 40 AND 100),
  ADD COLUMN totp_last_step  bigint,
  ADD COLUMN totp_enabled_at timestamptz;

-- mfa_at — время подтверждения второго фактора (NULL — сессия не повышена, /admin недоступен);
-- totp_pending — зашифрованный секрет на время настройки (только в этой сессии).
ALTER TABLE admin_sessions
  ADD COLUMN mfa_at       timestamptz,
  ADD COLUMN totp_pending bytea CHECK (totp_pending IS NULL OR length(totp_pending) BETWEEN 40 AND 100);

CREATE TABLE admin_recovery_codes (
  user_id   bigint NOT NULL REFERENCES admin_users (id) ON DELETE CASCADE,
  code_hash bytea NOT NULL CHECK (length(code_hash) = 32),
  used_at   timestamptz,
  PRIMARY KEY (user_id, code_hash)
);

REVOKE ALL ON admin_recovery_codes FROM PUBLIC;
GRANT UPDATE (totp_secret, totp_last_step, totp_enabled_at) ON admin_users TO goanime_app;
GRANT UPDATE (mfa_at, totp_pending) ON admin_sessions TO goanime_app;
GRANT SELECT, INSERT ON admin_recovery_codes TO goanime_app;
GRANT UPDATE (used_at) ON admin_recovery_codes TO goanime_app;

-- +goose Down
DROP TABLE admin_recovery_codes;
ALTER TABLE admin_sessions DROP COLUMN totp_pending, DROP COLUMN mfa_at;
ALTER TABLE admin_users DROP COLUMN totp_enabled_at, DROP COLUMN totp_last_step, DROP COLUMN totp_secret;
