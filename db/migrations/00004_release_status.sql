-- +goose Up
-- Статус выхода тайтла (не путать с content_status публикации на сайте).
CREATE TYPE release_status AS ENUM ('announced', 'ongoing', 'completed', 'paused', 'cancelled');
ALTER TABLE anime ADD COLUMN release_status release_status NOT NULL DEFAULT 'completed';
CREATE INDEX anime_pub_release_idx ON anime (release_status, id) WHERE status = 'published';

-- +goose Down
DROP INDEX IF EXISTS anime_pub_release_idx;
ALTER TABLE anime DROP COLUMN IF EXISTS release_status;
DROP TYPE IF EXISTS release_status;
