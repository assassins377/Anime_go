-- L3, этап 2: продолжение просмотра и история (docs/adr/0017-watch-progress.md).
-- Одна строка на зрителя и серию: позиция и длительность в секундах, время последнего сохранения.
-- История — те же строки по updated_at; приватна (видна только владельцу), админка её не показывает.
-- Удаление учётки или серии удаляет прогресс (ON DELETE CASCADE). Рантайм может очистить свою историю.
-- +goose Up
CREATE TABLE viewer_watch_progress (
  user_id      bigint NOT NULL REFERENCES viewer_users (id) ON DELETE CASCADE,
  episode_id   bigint NOT NULL REFERENCES episodes (id) ON DELETE CASCADE,
  position_sec integer NOT NULL CHECK (position_sec >= 0 AND position_sec <= 86400),
  duration_sec integer NOT NULL CHECK (duration_sec >= 0 AND duration_sec <= 86400),
  updated_at   timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY (user_id, episode_id),
  CHECK (duration_sec = 0 OR position_sec <= duration_sec)
);
CREATE INDEX viewer_watch_progress_recent_idx ON viewer_watch_progress (user_id, updated_at DESC);

GRANT SELECT, INSERT, DELETE ON viewer_watch_progress TO goanime_app;
GRANT UPDATE (position_sec, duration_sec, updated_at) ON viewer_watch_progress TO goanime_app;

-- +goose Down
DROP TABLE viewer_watch_progress;
