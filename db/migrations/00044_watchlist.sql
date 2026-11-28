-- +goose Up
-- Список «Буду смотреть» (ADR 0080): скрыт по умолчанию; публичность — отдельный переключатель.
CREATE TABLE viewer_watchlist (
  id         bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  viewer_id  bigint NOT NULL REFERENCES viewer_users (id) ON DELETE CASCADE,
  anime_id   bigint NOT NULL REFERENCES anime (id) ON DELETE CASCADE,
  created_at timestamptz NOT NULL DEFAULT now(),
  UNIQUE (viewer_id, anime_id)
);
CREATE INDEX viewer_watchlist_viewer_id_idx
  ON viewer_watchlist (viewer_id, id DESC);

ALTER TABLE viewer_users
  ADD COLUMN watchlist_public boolean NOT NULL DEFAULT false;

REVOKE ALL ON viewer_watchlist FROM PUBLIC;
GRANT SELECT, INSERT, DELETE ON viewer_watchlist TO goanime_app;
-- Identity: INSERT не требует USAGE на последовательность (как 00017).
GRANT UPDATE (watchlist_public) ON viewer_users TO goanime_app;

-- +goose Down
REVOKE UPDATE (watchlist_public) ON viewer_users FROM goanime_app;
ALTER TABLE viewer_users DROP COLUMN IF EXISTS watchlist_public;
DROP TABLE IF EXISTS viewer_watchlist;
