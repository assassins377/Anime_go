-- +goose Up
-- «Новые в каталоге» сортируются по published_at; «Подборка» — по featured_rank среди опубликованных.
CREATE INDEX anime_pub_published_idx ON anime (published_at DESC, id DESC) WHERE status = 'published';
CREATE INDEX anime_pub_featured_idx  ON anime (featured_rank) WHERE status = 'published' AND featured_rank IS NOT NULL;

-- +goose Down
DROP INDEX IF EXISTS anime_pub_featured_idx;
DROP INDEX IF EXISTS anime_pub_published_idx;
