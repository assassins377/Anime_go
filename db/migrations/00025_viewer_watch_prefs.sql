-- L3: настройки «запоминать прогресс» и «показывать блок на главной» (docs/adr/0030-continue-watching-home.md).
-- Forward-fix: колонки с DEFAULT true — существующие зрители сохраняют прежнее поведение;
-- отключать запись прогресса и показ блока они могут в настройках аккаунта. Данных не переписываем.
-- +goose Up
ALTER TABLE viewer_users
  ADD COLUMN remember_progress boolean NOT NULL DEFAULT true,
  ADD COLUMN show_continue_watching boolean NOT NULL DEFAULT true;
GRANT UPDATE (remember_progress, show_continue_watching) ON viewer_users TO goanime_app;

-- +goose Down
REVOKE UPDATE (remember_progress, show_continue_watching) ON viewer_users FROM goanime_app;
ALTER TABLE viewer_users
  DROP COLUMN remember_progress,
  DROP COLUMN show_continue_watching;
