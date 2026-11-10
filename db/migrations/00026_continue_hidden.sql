-- L3: скрытие карточки «Продолжить просмотр» без удаления прогресса (docs/adr/0030-continue-watching-home.md).
-- Forward-fix: NULL — карточка видна (прежнее поведение); «Убрать» пишет now(), новое сохранение прогресса обнуляет колонку.
-- +goose Up
ALTER TABLE viewer_watch_progress
  ADD COLUMN continue_hidden_at timestamptz;
GRANT UPDATE (continue_hidden_at) ON viewer_watch_progress TO goanime_app;

-- +goose Down
REVOKE UPDATE (continue_hidden_at) ON viewer_watch_progress FROM goanime_app;
ALTER TABLE viewer_watch_progress
  DROP COLUMN continue_hidden_at;
