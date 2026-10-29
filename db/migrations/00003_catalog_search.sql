-- +goose Up
-- Поиск по названию: ILIKE '%q%' с триграммным индексом (pg_trgm, contrib в образе postgres).
-- CREATE EXTENSION требует прав владельца БД; на managed-хостинге включить заранее.
CREATE EXTENSION IF NOT EXISTS pg_trgm;
CREATE INDEX anime_pub_title_trgm_idx ON anime USING gin (title gin_trgm_ops) WHERE status = 'published';
-- Сортировка «по названию».
CREATE INDEX anime_pub_title_idx ON anime (title, id) WHERE status = 'published';

-- +goose Down
DROP INDEX IF EXISTS anime_pub_title_idx;
DROP INDEX IF EXISTS anime_pub_title_trgm_idx;
-- Расширение не удаляется: им могут пользоваться другие объекты БД.
