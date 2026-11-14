-- L4, английский интерфейс (docs/adr/0038-english-ui.md): необязательные английские
-- название и описание тайтла. Публичные страницы показывают их при lang=en, иначе русские.
-- Поиск также идёт по title_en. Админка правит поля; подписи формы остаются на русском.
-- +goose Up
ALTER TABLE anime ADD COLUMN title_en text NOT NULL DEFAULT ''
  CHECK (length(title_en) <= 256);
ALTER TABLE anime ADD COLUMN synopsis_en text NOT NULL DEFAULT ''
  CHECK (length(synopsis_en) <= 5000);

CREATE INDEX anime_pub_title_en_trgm_idx ON anime USING gin (title_en gin_trgm_ops)
  WHERE status = 'published' AND title_en <> '';

GRANT UPDATE (title_en, synopsis_en) ON anime TO goanime_app;

-- +goose Down
REVOKE UPDATE (title_en, synopsis_en) ON anime FROM goanime_app;
DROP INDEX IF EXISTS anime_pub_title_en_trgm_idx;
ALTER TABLE anime DROP COLUMN synopsis_en;
ALTER TABLE anime DROP COLUMN title_en;
