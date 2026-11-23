-- L3: подтверждение критических действий админки ключом доступа (docs/adr/0064-admin-action-passkey-confirm.md).
-- Одноразовый вызов привязан к сессии, действию, цели и хешу параметров; срок — минуты.
-- +goose Up
CREATE TABLE admin_webauthn_action_challenges (
  session_hash  bytea NOT NULL CHECK (length(session_hash) = 32),
  purpose       text NOT NULL CHECK (purpose IN ('staff.disable', 'staff.enable', 'viewer.disable', 'viewer.enable')),
  user_id       bigint NOT NULL REFERENCES admin_users (id) ON DELETE CASCADE,
  target_type   text NOT NULL CHECK (target_type IN ('admin_user', 'viewer_user')),
  target_id     bigint NOT NULL CHECK (target_id > 0),
  params_hash   bytea NOT NULL CHECK (length(params_hash) = 32),
  data          bytea NOT NULL CHECK (length(data) <= 8192),
  expires_at    timestamptz NOT NULL,
  PRIMARY KEY (session_hash)
);
CREATE INDEX admin_webauthn_action_challenges_exp_idx ON admin_webauthn_action_challenges (expires_at);

REVOKE ALL ON admin_webauthn_action_challenges FROM PUBLIC;
GRANT SELECT, INSERT, DELETE ON admin_webauthn_action_challenges TO goanime_app;
GRANT UPDATE (purpose, user_id, target_type, target_id, params_hash, data, expires_at) ON admin_webauthn_action_challenges TO goanime_app;

-- Блокировка модератора (ADR 0036) не имела права на admin_users.disabled у goanime_app.
-- Колонка по-прежнему без GRANT UPDATE: только SECURITY DEFINER и только role = 'moderator'.
-- +goose StatementBegin
CREATE FUNCTION admin_set_moderator_disabled(p_id bigint, p_disabled boolean) RETURNS bigint
LANGUAGE plpgsql SECURITY DEFINER SET search_path = public, pg_temp AS $$
DECLARE n bigint;
BEGIN
  UPDATE admin_users SET disabled = p_disabled
  WHERE id = p_id AND role = 'moderator';
  GET DIAGNOSTICS n = ROW_COUNT;
  RETURN n;
END;
$$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION admin_set_moderator_disabled(bigint, boolean) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION admin_set_moderator_disabled(bigint, boolean) TO goanime_app;

-- +goose Down
DROP FUNCTION admin_set_moderator_disabled(bigint, boolean);
DROP TABLE admin_webauthn_action_challenges;
