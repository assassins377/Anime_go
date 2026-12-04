-- Самостоятельная выгрузка данных и удаление аккаунта зрителем (ADR 0087).
-- delete_viewer_accounts — единственный путь удаления учёток зрителей: самостоятельное удаление
-- (viewer_delete_self), удаление по запросу (bin/admin viewer-delete) и удаление неактивных
-- (bin/admin retention-purge, ADR 0086). Каскад — существующие ON DELETE: личные данные удаляются,
-- комментарии, обращения и жалобы остаются без привязки к аккаунту («Удалённый аккаунт»).
-- Дополнительно удаляются приглашения, по которым создан аккаунт (в них адрес почты; ON DELETE
-- SET NULL оставил бы адрес). Файлы аватаров удаляет приложение сразу и avatars-gc (ADR 0085).
-- +goose Up
-- +goose StatementBegin
-- Возвращает число удалённых учёток.
CREATE FUNCTION delete_viewer_accounts(p_ids bigint[]) RETURNS bigint
LANGUAGE plpgsql SECURITY DEFINER SET search_path = public, pg_temp AS $$
DECLARE
  n bigint;
BEGIN
  IF p_ids IS NULL OR cardinality(p_ids) = 0 THEN
    RETURN 0;
  END IF;
  IF cardinality(p_ids) > 5000 THEN
    RAISE EXCEPTION 'delete_viewer_accounts: не больше 5000 учёток за вызов' USING ERRCODE = '22023';
  END IF;
  DELETE FROM viewer_invites i WHERE i.user_id = ANY (p_ids);
  DELETE FROM viewer_users u WHERE u.id = ANY (p_ids);
  GET DIAGNOSTICS n = ROW_COUNT;
  RETURN n;
END;
$$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION delete_viewer_accounts(bigint[]) FROM PUBLIC;

-- Самостоятельное удаление: владелец — только из действующей сессии (хеш токена), пароль проверяет
-- приложение до вызова. status: ok / no_session / disabled / sanctioned.
-- sanctioned — есть действующая санкция (любого вида): удаление по запросу через персонал (ADR 0087),
-- чтобы удаление с повторной регистрацией не снимало ограничение.
-- +goose StatementBegin
CREATE FUNCTION viewer_delete_self(p_token_hash bytea) RETURNS text
LANGUAGE plpgsql SECURITY DEFINER SET search_path = public, pg_temp AS $$
DECLARE
  v_uid bigint;
  v_disabled boolean;
BEGIN
  SELECT s.user_id INTO v_uid FROM viewer_sessions s
  WHERE s.token_hash = p_token_hash AND s.revoked_at IS NULL AND s.expires_at > now();
  IF NOT FOUND THEN
    RETURN 'no_session';
  END IF;
  SELECT u.disabled INTO v_disabled FROM viewer_users u WHERE u.id = v_uid FOR UPDATE;
  IF NOT FOUND THEN
    RETURN 'no_session';
  END IF;
  IF v_disabled THEN
    RETURN 'disabled';
  END IF;
  IF EXISTS (SELECT 1 FROM viewer_sanctions sn
             WHERE sn.viewer_id = v_uid AND sn.revoked_at IS NULL
               AND sn.starts_at <= now() AND (sn.ends_at IS NULL OR sn.ends_at > now())) THEN
    RETURN 'sanctioned';
  END IF;
  PERFORM delete_viewer_accounts(ARRAY[v_uid]);
  RETURN 'ok';
END;
$$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION viewer_delete_self(bytea) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION viewer_delete_self(bytea) TO goanime_app;

-- +goose Down
DROP FUNCTION IF EXISTS viewer_delete_self(bytea);
DROP FUNCTION IF EXISTS delete_viewer_accounts(bigint[]);
