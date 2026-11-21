-- L3: вход в админку по ключу доступа вместо пароля, затем TOTP (docs/adr/0062-admin-passkey-login.md).
-- Вызов usernameless (discoverable) привязан к cookie до сессии, поэтому user_id для purpose
-- 'discover' неизвестен и хранится NULL. Назначения login/register/enroll по-прежнему требуют user_id
-- (enroll добавлен в 00023).
-- +goose Up
ALTER TABLE admin_webauthn_challenges DROP CONSTRAINT admin_webauthn_challenges_purpose_check;
ALTER TABLE admin_webauthn_challenges ADD CONSTRAINT admin_webauthn_challenges_purpose_check
  CHECK (purpose IN ('login', 'register', 'enroll', 'discover'));
ALTER TABLE admin_webauthn_challenges ALTER COLUMN user_id DROP NOT NULL;
ALTER TABLE admin_webauthn_challenges ADD CONSTRAINT admin_webauthn_challenges_user_purpose_chk
  CHECK (
    (purpose IN ('login', 'register', 'enroll') AND user_id IS NOT NULL) OR
    (purpose = 'discover' AND user_id IS NULL)
  );

-- +goose Down
DELETE FROM admin_webauthn_challenges WHERE purpose = 'discover' OR user_id IS NULL;
ALTER TABLE admin_webauthn_challenges DROP CONSTRAINT admin_webauthn_challenges_user_purpose_chk;
ALTER TABLE admin_webauthn_challenges ALTER COLUMN user_id SET NOT NULL;
ALTER TABLE admin_webauthn_challenges DROP CONSTRAINT admin_webauthn_challenges_purpose_check;
ALTER TABLE admin_webauthn_challenges ADD CONSTRAINT admin_webauthn_challenges_purpose_check
  CHECK (purpose IN ('login', 'register', 'enroll'));
