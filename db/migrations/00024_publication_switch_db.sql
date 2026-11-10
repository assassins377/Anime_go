-- L3 O3 (docs/adr/0028-l3-hardening-o2-o4.md): выключатель публикации на уровне БД.
-- 1. kill_switches — состояние выключателей в БД (пока только 'publication'). Меняет только владелец
--    схемы (bin/admin publication on|off под мигратором); goanime_app — SELECT; строку нельзя удалить.
-- 2. publication_guard — BEFORE-триггер на anime и episodes: перевод в 'published' (UPDATE или INSERT)
--    при выключенной публикации — ошибка SQLSTATE HPP01, для любой роли без отключения триггеров,
--    в том числе для ручного SQL под мигратором. Нет строки — публикация запрещена (fail-closed).
-- 3. Журнал: каждое переключение и каждая смена статуса публикации не из приложения (current_user не
--    goanime_app; приложение пишет журнал само) — запись в admin_audit_log (actor 'sql:<session_user>'
--    или значение goanime.actor от bin/admin).
-- Остаточный риск: владелец схемы и суперпользователь могут отключить или удалить триггер (DDL) —
-- ADR 0028.
-- +goose Up
CREATE TABLE kill_switches (
  name       text PRIMARY KEY CHECK (name IN ('publication')),
  enabled    boolean NOT NULL,
  changed_at timestamptz NOT NULL DEFAULT now(),
  changed_by text NOT NULL DEFAULT current_user CHECK (length(changed_by) BETWEEN 1 AND 64)
);
INSERT INTO kill_switches (name, enabled, changed_by) VALUES ('publication', true, 'migration');
GRANT SELECT ON kill_switches TO goanime_app;

-- +goose StatementBegin
CREATE FUNCTION kill_switch_actor() RETURNS text LANGUAGE sql STABLE SET search_path = public, pg_temp AS $$
  SELECT left(COALESCE(NULLIF(current_setting('goanime.actor', true), ''), 'sql:' || session_user), 64)
$$;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE FUNCTION kill_switches_guard() RETURNS trigger LANGUAGE plpgsql SET search_path = public, pg_temp AS $$
BEGIN
  IF TG_OP IN ('DELETE', 'TRUNCATE') THEN
    RAISE EXCEPTION 'kill_switches: строки не удаляются (выключите: enabled = false)' USING ERRCODE = 'HPP02';
  END IF;
  IF TG_OP = 'INSERT' THEN
    RAISE EXCEPTION 'kill_switches: новые выключатели — только миграцией' USING ERRCODE = 'HPP02';
  END IF;
  NEW.changed_at := now();
  NEW.changed_by := kill_switch_actor();
  RETURN NEW;
END $$;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE FUNCTION kill_switches_audit() RETURNS trigger LANGUAGE plpgsql SET search_path = public, pg_temp AS $$
BEGIN
  IF NEW.enabled IS DISTINCT FROM OLD.enabled THEN
    INSERT INTO admin_audit_log (actor, action, object_type, details)
    VALUES (kill_switch_actor(), 'kill_switch.' || NEW.name || CASE WHEN NEW.enabled THEN '_on' ELSE '_off' END, 'kill_switch',
            jsonb_build_object('session_user', session_user::text, 'current_user', current_user::text));
  END IF;
  RETURN NULL;
END $$;
-- +goose StatementEnd
CREATE TRIGGER kill_switches_guard BEFORE INSERT OR UPDATE OR DELETE ON kill_switches
  FOR EACH ROW EXECUTE FUNCTION kill_switches_guard();
CREATE TRIGGER kill_switches_no_truncate BEFORE TRUNCATE ON kill_switches
  FOR EACH STATEMENT EXECUTE FUNCTION kill_switches_guard();
CREATE TRIGGER kill_switches_audit AFTER UPDATE ON kill_switches
  FOR EACH ROW EXECUTE FUNCTION kill_switches_audit();

-- +goose StatementBegin
CREATE FUNCTION publication_guard() RETURNS trigger LANGUAGE plpgsql SET search_path = public, pg_temp AS $$
BEGIN
  IF NEW.status = 'published' AND (TG_OP = 'INSERT' OR OLD.status IS DISTINCT FROM 'published')
     AND NOT COALESCE((SELECT k.enabled FROM kill_switches k WHERE k.name = 'publication'), false) THEN
    RAISE EXCEPTION 'публикация выключена (kill_switches.publication = false)' USING ERRCODE = 'HPP01';
  END IF;
  RETURN NEW;
END $$;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE FUNCTION publication_audit() RETURNS trigger LANGUAGE plpgsql SET search_path = public, pg_temp AS $$
DECLARE
  kind text := CASE TG_TABLE_NAME WHEN 'anime' THEN 'anime' ELSE 'episode' END;
BEGIN
  IF current_user = 'goanime_app' THEN
    RETURN NULL; -- приложение пишет журнал само (manage.Service)
  END IF;
  IF TG_OP = 'INSERT' AND NEW.status = 'published' OR TG_OP = 'UPDATE' AND NEW.status IS DISTINCT FROM OLD.status THEN
    INSERT INTO admin_audit_log (actor, action, object_type, object_id, details)
    VALUES (kill_switch_actor(), 'sql.' || kind || CASE WHEN NEW.status = 'published' THEN '_publish' ELSE '_unpublish' END,
            kind, NEW.id, jsonb_build_object('op', TG_OP, 'session_user', session_user::text, 'current_user', current_user::text));
  END IF;
  RETURN NULL;
END $$;
-- +goose StatementEnd
CREATE TRIGGER anime_publication_guard BEFORE INSERT OR UPDATE OF status ON anime
  FOR EACH ROW EXECUTE FUNCTION publication_guard();
CREATE TRIGGER episodes_publication_guard BEFORE INSERT OR UPDATE OF status ON episodes
  FOR EACH ROW EXECUTE FUNCTION publication_guard();
CREATE TRIGGER anime_publication_audit AFTER INSERT OR UPDATE OF status ON anime
  FOR EACH ROW EXECUTE FUNCTION publication_audit();
CREATE TRIGGER episodes_publication_audit AFTER INSERT OR UPDATE OF status ON episodes
  FOR EACH ROW EXECUTE FUNCTION publication_audit();

REVOKE ALL ON FUNCTION kill_switch_actor(), kill_switches_guard(), kill_switches_audit(), publication_guard(), publication_audit() FROM PUBLIC;

-- +goose Down
DROP TRIGGER episodes_publication_audit ON episodes;
DROP TRIGGER anime_publication_audit ON anime;
DROP TRIGGER episodes_publication_guard ON episodes;
DROP TRIGGER anime_publication_guard ON anime;
DROP FUNCTION publication_audit();
DROP FUNCTION publication_guard();
DROP TABLE kill_switches;
DROP FUNCTION kill_switches_audit();
DROP FUNCTION kill_switches_guard();
DROP FUNCTION kill_switch_actor();
