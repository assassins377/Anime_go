-- +goose Up
-- Избранное зрителя (ADR 0056): список, скрытый по умолчанию; публичность — отдельный переключатель.
CREATE TABLE viewer_favorites (
  id         bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  viewer_id  bigint NOT NULL REFERENCES viewer_users (id) ON DELETE CASCADE,
  anime_id   bigint NOT NULL REFERENCES anime (id) ON DELETE CASCADE,
  created_at timestamptz NOT NULL DEFAULT now(),
  UNIQUE (viewer_id, anime_id)
);
CREATE INDEX viewer_favorites_viewer_id_idx
  ON viewer_favorites (viewer_id, id DESC);

ALTER TABLE viewer_users
  ADD COLUMN favorites_public boolean NOT NULL DEFAULT false;

REVOKE ALL ON viewer_favorites FROM PUBLIC;
GRANT SELECT, INSERT, DELETE ON viewer_favorites TO goanime_app;
-- Identity: INSERT не требует USAGE на последовательность (как 00017).
GRANT UPDATE (favorites_public) ON viewer_users TO goanime_app;

-- +goose Down
REVOKE UPDATE (favorites_public) ON viewer_users FROM goanime_app;
ALTER TABLE viewer_users DROP COLUMN IF EXISTS favorites_public;
DROP TABLE IF EXISTS viewer_favorites;
