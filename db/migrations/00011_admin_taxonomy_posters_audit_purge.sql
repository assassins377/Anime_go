-- L2, этап 4: постеры, жанры/студии/связи/«Подборка» из админки, срок хранения журнала (ADR 0008).
-- +goose Up
-- Постер: случайный ключ файла (32 hex), файл <key>.jpg в APP_POSTER_UPLOAD_DIR (вне web root).
ALTER TABLE anime ADD COLUMN poster_key text UNIQUE CHECK (poster_key ~ '^[0-9a-f]{32}$');

GRANT UPDATE (featured_rank, poster_key) ON anime TO goanime_app;
GRANT INSERT, DELETE ON genres, studios, anime_genres, anime_studios, anime_relations TO goanime_app;
GRANT UPDATE (name) ON genres, studios TO goanime_app;

-- Очистка журнала по сроку хранения: только владелец (goanime_migrator, bin/admin audit-purge), только записи
-- старше 30 дней и только при явном флаге транзакции goanime.audit_purge = 'on'. UPDATE и TRUNCATE — по-прежнему никогда.
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION admin_audit_log_append_only() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
  IF TG_OP = 'DELETE'
     AND current_setting('goanime.audit_purge', true) = 'on'
     AND current_user = (SELECT pg_get_userbyid(relowner) FROM pg_class WHERE oid = TG_RELID)
     AND OLD.at < now() - interval '30 days' THEN
    RETURN OLD;
  END IF;
  RAISE EXCEPTION 'admin_audit_log: журнал только дополняется (%)', TG_OP USING ERRCODE = 'insufficient_privilege';
END $$;
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION admin_audit_log_append_only() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
  RAISE EXCEPTION 'admin_audit_log: журнал только дополняется (%)', TG_OP USING ERRCODE = 'insufficient_privilege';
END $$;
-- +goose StatementEnd
REVOKE UPDATE (name) ON genres, studios FROM goanime_app;
REVOKE INSERT, DELETE ON genres, studios, anime_genres, anime_studios, anime_relations FROM goanime_app;
REVOKE UPDATE (featured_rank, poster_key) ON anime FROM goanime_app;
ALTER TABLE anime DROP COLUMN poster_key;
