-- Права рантайм-роли goanime_app (docs/adr/0003-db-roles.md). Роль создаёт scripts/db/roles.sql до миграций.
-- Правило: каждая новая таблица/последовательность получает явный GRANT в своей миграции
-- (или осознанно остаётся без прав); internal/db/migtest/privileges_test.go сверяет полную матрицу.
-- Сейчас приложение только читает (db/queries/catalog.sql — только SELECT).
-- +goose Up
-- +goose StatementBegin
DO $$
BEGIN
  IF NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'goanime_app') THEN
    RAISE EXCEPTION 'роль goanime_app не создана: выполните scripts/db/setup-roles.sh';
  END IF;
END $$;
-- +goose StatementEnd
REVOKE ALL ON ALL TABLES IN SCHEMA public FROM PUBLIC;
REVOKE ALL ON ALL SEQUENCES IN SCHEMA public FROM PUBLIC;
GRANT SELECT ON genres, studios, anime, anime_genres, anime_studios, episodes, anime_relations TO goanime_app;

-- +goose Down
REVOKE ALL ON genres, studios, anime, anime_genres, anime_studios, episodes, anime_relations FROM goanime_app;
