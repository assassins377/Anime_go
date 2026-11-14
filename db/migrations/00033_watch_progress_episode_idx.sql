-- L3: индекс по episode_id для «Продолжить» на странице тайтла и очистки прогресса тайтла (ADR 0044).
-- Таблица viewer_watch_progress уже есть (00018); колонок не добавляем.
-- +goose Up
CREATE INDEX viewer_watch_progress_episode_id_idx ON viewer_watch_progress (episode_id);

-- +goose Down
DROP INDEX IF EXISTS viewer_watch_progress_episode_id_idx;
