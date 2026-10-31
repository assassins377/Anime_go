-- L2, этап 1: вход администратора (docs/adr/0005-admin-auth.md).
-- Учётные записи создаёт только CLI bin/admin под goanime_migrator; приложение (goanime_app)
-- читает учётки, создаёт и продлевает/отзывает сессии и ведёт счётчики неудачных входов.
-- +goose Up
CREATE TABLE admin_users (
  id                  bigserial PRIMARY KEY,
  username            text NOT NULL UNIQUE CHECK (username ~ '^[a-z0-9][a-z0-9._-]{2,31}$'),
  password_hash       text NOT NULL CHECK (password_hash LIKE '$argon2id$%'),
  disabled            boolean NOT NULL DEFAULT false,
  created_at          timestamptz NOT NULL DEFAULT now(),
  password_changed_at timestamptz NOT NULL DEFAULT now()
);

-- Токен сессии хранится только как sha256 (32 байта); сам токен — лишь в cookie.
CREATE TABLE admin_sessions (
  token_hash   bytea PRIMARY KEY CHECK (length(token_hash) = 32),
  user_id      bigint NOT NULL REFERENCES admin_users (id) ON DELETE CASCADE,
  created_at   timestamptz NOT NULL DEFAULT now(),
  last_seen_at timestamptz NOT NULL DEFAULT now(),
  expires_at   timestamptz NOT NULL,
  revoked_at   timestamptz,
  CHECK (expires_at > created_at)
);
CREATE INDEX admin_sessions_user_idx ON admin_sessions (user_id);

-- Ограничение частоты входа в PostgreSQL (L2: «PostgreSQL rate limiting»): окно и число неудач по ключу
-- (ip:<адрес или подсеть> / user:<sha256 имени>). Строк — не больше числа ключей, не попыток.
CREATE TABLE login_throttle (
  key          text PRIMARY KEY CHECK (length(key) BETWEEN 1 AND 100),
  window_start timestamptz NOT NULL,
  failures     integer NOT NULL CHECK (failures >= 0)
);

REVOKE ALL ON admin_users, admin_sessions, login_throttle FROM PUBLIC;
REVOKE ALL ON SEQUENCE admin_users_id_seq FROM PUBLIC;
GRANT SELECT ON admin_users TO goanime_app;
GRANT SELECT, INSERT ON admin_sessions TO goanime_app;
GRANT UPDATE (last_seen_at, revoked_at) ON admin_sessions TO goanime_app;
GRANT SELECT, INSERT ON login_throttle TO goanime_app;
GRANT UPDATE (window_start, failures) ON login_throttle TO goanime_app;

-- +goose Down
DROP TABLE login_throttle;
DROP TABLE admin_sessions;
DROP TABLE admin_users;
