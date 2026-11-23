-- L3: назначение и снятие роли администратора (docs/adr/0066-admin-role-management.md).
-- Роль по-прежнему не меняется обычным UPDATE: только эта функция, и только admin ↔ moderator.
-- +goose Up
ALTER TABLE admin_webauthn_action_challenges DROP CONSTRAINT admin_webauthn_action_challenges_purpose_check;
ALTER TABLE admin_webauthn_action_challenges ADD CONSTRAINT admin_webauthn_action_challenges_purpose_check
  CHECK (purpose IN (
    'staff.disable', 'staff.enable', 'viewer.disable', 'viewer.enable',
    'staff.grant_admin', 'staff.revoke_admin'
  ));

-- p_role — новая роль цели: 'admin' (назначить) или 'moderator' (снять; единственная не-админская роль).
-- Возвращает ok / forbidden / self / not_found / no_change / disabled / last_admin / invalid.
-- +goose StatementBegin
CREATE FUNCTION admin_set_staff_role(p_actor bigint, p_id bigint, p_role text) RETURNS text
LANGUAGE plpgsql SECURITY DEFINER SET search_path = public, pg_temp AS $$
DECLARE
  t_role text;
  t_disabled boolean;
  n_admins integer;
BEGIN
  IF p_role IS NULL OR p_role NOT IN ('admin', 'moderator') THEN
    RETURN 'invalid';
  END IF;
  IF NOT EXISTS (SELECT 1 FROM admin_users WHERE id = p_actor AND role = 'admin' AND NOT disabled) THEN
    RETURN 'forbidden';
  END IF;
  IF p_id IS NULL OR p_id = p_actor THEN
    RETURN 'self';
  END IF;
  -- Блокировка действующих администраторов, чтобы два одновременных снятия не оставили систему без admin.
  PERFORM 1 FROM admin_users WHERE role = 'admin' AND NOT disabled FOR UPDATE;
  SELECT role, disabled INTO t_role, t_disabled FROM admin_users WHERE id = p_id;
  IF NOT FOUND THEN
    RETURN 'not_found';
  END IF;
  IF t_role = p_role THEN
    RETURN 'no_change';
  END IF;
  IF p_role = 'admin' AND t_role IS DISTINCT FROM 'moderator' THEN
    RETURN 'invalid';
  END IF;
  IF p_role = 'moderator' AND t_role IS DISTINCT FROM 'admin' THEN
    RETURN 'invalid';
  END IF;
  IF p_role = 'admin' AND t_disabled THEN
    RETURN 'disabled';
  END IF;
  IF p_role = 'moderator' AND NOT t_disabled THEN
    SELECT count(*) INTO n_admins FROM admin_users WHERE role = 'admin' AND NOT disabled AND id <> p_id;
    IF n_admins < 1 THEN
      RETURN 'last_admin';
    END IF;
  END IF;
  UPDATE admin_users SET role = p_role WHERE id = p_id;
  UPDATE admin_sessions SET revoked_at = now() WHERE user_id = p_id AND revoked_at IS NULL;
  RETURN 'ok';
END;
$$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION admin_set_staff_role(bigint, bigint, text) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION admin_set_staff_role(bigint, bigint, text) TO goanime_app;

-- +goose Down
DROP FUNCTION admin_set_staff_role(bigint, bigint, text);
ALTER TABLE admin_webauthn_action_challenges DROP CONSTRAINT admin_webauthn_action_challenges_purpose_check;
ALTER TABLE admin_webauthn_action_challenges ADD CONSTRAINT admin_webauthn_action_challenges_purpose_check
  CHECK (purpose IN ('staff.disable', 'staff.enable', 'viewer.disable', 'viewer.enable'));
