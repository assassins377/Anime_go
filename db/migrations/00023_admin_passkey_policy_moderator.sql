-- L3, O1 (docs/adr/0027-mandatory-passkey-moderator.md): обязательный ключ доступа и роль Moderator.
-- 1. admin_users.role — admin | moderator. Существующие учётки — admin (как было). Роль не меняется
--    рантаймом: goanime_app не получает UPDATE(role) и INSERT на admin_users; модератора создаёт только
--    функция admin_create_moderator (проверяет, что автор — действующий admin, роль жёстко 'moderator').
-- 2. admin_sessions.auth_method — чем повышена сессия (totp | recovery | passkey | totp_fallback):
--    пометка «контролируемого» входа по коду при APP_ADMIN_PASSKEY_REQUIRED=true.
-- 3. admin_passkey_enrollments — одноразовые коды регистрации первого ключа (bin/admin passkey-enroll):
--    хранится только sha256, срок не больше 15 минут; рантайм — SELECT и UPDATE(used_at).
-- 4. Вызовы WebAuthn с назначением 'enroll' (регистрация по коду, ключ вызова — sha256 кода).
-- +goose Up
ALTER TABLE admin_users ADD COLUMN role text NOT NULL DEFAULT 'admin' CHECK (role IN ('admin', 'moderator'));

ALTER TABLE admin_sessions ADD COLUMN auth_method text
  CHECK (auth_method IS NULL OR auth_method IN ('totp', 'recovery', 'passkey', 'totp_fallback'));

ALTER TABLE admin_webauthn_challenges DROP CONSTRAINT admin_webauthn_challenges_purpose_check;
ALTER TABLE admin_webauthn_challenges ADD CONSTRAINT admin_webauthn_challenges_purpose_check
  CHECK (purpose IN ('login', 'register', 'enroll'));

CREATE TABLE admin_passkey_enrollments (
  id          bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  user_id     bigint NOT NULL REFERENCES admin_users (id) ON DELETE CASCADE,
  code_hash   bytea NOT NULL UNIQUE CHECK (length(code_hash) = 32),
  created_at  timestamptz NOT NULL DEFAULT now(),
  expires_at  timestamptz NOT NULL,
  used_at     timestamptz,
  revoked_at  timestamptz,
  CHECK (expires_at > created_at AND expires_at <= created_at + interval '15 minutes')
);
CREATE INDEX admin_passkey_enrollments_user_idx ON admin_passkey_enrollments (user_id, id);

REVOKE ALL ON admin_passkey_enrollments FROM PUBLIC;
REVOKE ALL ON SEQUENCE admin_passkey_enrollments_id_seq FROM PUBLIC;
GRANT SELECT ON admin_passkey_enrollments TO goanime_app;
GRANT UPDATE (used_at) ON admin_passkey_enrollments TO goanime_app;

-- Создание модератора из админки. SECURITY DEFINER владельца схемы: рантайм не получает INSERT на
-- admin_users и не может создать учётку admin. NULL — автор не действующий admin (вызывающий код — 403).
-- +goose StatementBegin
CREATE FUNCTION admin_create_moderator(p_actor bigint, p_username text, p_password_hash text) RETURNS bigint
LANGUAGE sql SECURITY DEFINER SET search_path = public, pg_temp AS $$
  INSERT INTO admin_users (username, password_hash, role)
  SELECT p_username, p_password_hash, 'moderator'
  WHERE EXISTS (SELECT 1 FROM admin_users WHERE id = p_actor AND role = 'admin' AND NOT disabled)
  RETURNING id
$$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION admin_create_moderator(bigint, text, text) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION admin_create_moderator(bigint, text, text) TO goanime_app;

-- +goose Down
DROP FUNCTION admin_create_moderator(bigint, text, text);
DROP TABLE admin_passkey_enrollments;
DELETE FROM admin_webauthn_challenges WHERE purpose = 'enroll';
ALTER TABLE admin_webauthn_challenges DROP CONSTRAINT admin_webauthn_challenges_purpose_check;
ALTER TABLE admin_webauthn_challenges ADD CONSTRAINT admin_webauthn_challenges_purpose_check
  CHECK (purpose IN ('login', 'register'));
ALTER TABLE admin_sessions DROP COLUMN auth_method;
-- Без колонки роли модератор стал бы администратором: при откате модераторы удаляются (fail-closed).
DELETE FROM admin_users WHERE role = 'moderator';
ALTER TABLE admin_users DROP COLUMN role;
