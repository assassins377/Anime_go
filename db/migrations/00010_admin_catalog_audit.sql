-- L2, этап 3: админка каталога и журнал действий (docs/adr/0007-admin-catalog-audit.md).
-- goanime_app получает запись в anime/episodes (только через админку под повышенной сессией),
-- журнал admin_audit_log — только SELECT и INSERT; UPDATE/DELETE/TRUNCATE запрещены и правами,
-- и триггером (журнал только дополняется, даже владельцем — до явного DROP миграцией).
-- +goose Up
CREATE TABLE admin_audit_log (
  id          bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  at          timestamptz NOT NULL DEFAULT now(),
  actor_id    bigint,                                   -- без FK: запись переживает удаление учётки
  actor       text NOT NULL CHECK (length(actor) BETWEEN 1 AND 64),
  action      text NOT NULL CHECK (action ~ '^[a-z_]+\.[a-z_]+$' AND length(action) <= 64),
  object_type text NOT NULL DEFAULT '' CHECK (length(object_type) <= 32),
  object_id   bigint,
  ip          text NOT NULL DEFAULT '' CHECK (length(ip) <= 64),
  details     jsonb NOT NULL DEFAULT '{}'::jsonb CHECK (pg_column_size(details) <= 16384)
);
CREATE INDEX admin_audit_log_at_idx ON admin_audit_log (at DESC, id DESC);
CREATE INDEX admin_audit_log_object_idx ON admin_audit_log (object_type, object_id, id DESC);

-- +goose StatementBegin
CREATE FUNCTION admin_audit_log_append_only() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
  RAISE EXCEPTION 'admin_audit_log: журнал только дополняется (%)', TG_OP USING ERRCODE = 'insufficient_privilege';
END $$;
-- +goose StatementEnd
CREATE TRIGGER admin_audit_log_no_update BEFORE UPDATE OR DELETE ON admin_audit_log
  FOR EACH ROW EXECUTE FUNCTION admin_audit_log_append_only();
CREATE TRIGGER admin_audit_log_no_truncate BEFORE TRUNCATE ON admin_audit_log
  FOR EACH STATEMENT EXECUTE FUNCTION admin_audit_log_append_only();

REVOKE ALL ON admin_audit_log FROM PUBLIC;
REVOKE ALL ON FUNCTION admin_audit_log_append_only() FROM PUBLIC;
GRANT SELECT, INSERT ON admin_audit_log TO goanime_app;

-- Каталог: создание, правка разрешённых колонок, публикация/снятие, удаление.
GRANT INSERT, DELETE ON anime, episodes TO goanime_app;
GRANT UPDATE (title, synopsis, kind, year, age_rating, release_status, status, published_at, updated_at) ON anime TO goanime_app;
GRANT UPDATE (number, title, status, published_at, updated_at) ON episodes TO goanime_app;

-- +goose Down
REVOKE UPDATE (number, title, status, published_at, updated_at) ON episodes FROM goanime_app;
REVOKE UPDATE (title, synopsis, kind, year, age_rating, release_status, status, published_at, updated_at) ON anime FROM goanime_app;
REVOKE INSERT, DELETE ON anime, episodes FROM goanime_app;
DROP TABLE admin_audit_log;
DROP FUNCTION admin_audit_log_append_only();
