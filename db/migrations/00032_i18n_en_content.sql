-- L4, английский контент (docs/adr/0042-english-content.md): необязательные английские
-- названия жанров, студий и серий, поля статей, предпочитаемый язык писем зрителя.
-- Показ на публичных страницах и язык писем — за флагом i18n_en_content (ADR 0043).
-- +goose Up
ALTER TABLE genres ADD COLUMN name_en text NOT NULL DEFAULT ''
  CHECK (length(name_en) <= 64);
ALTER TABLE studios ADD COLUMN name_en text NOT NULL DEFAULT ''
  CHECK (length(name_en) <= 128);
ALTER TABLE episodes ADD COLUMN title_en text NOT NULL DEFAULT ''
  CHECK (length(title_en) <= 256);

ALTER TABLE articles ADD COLUMN title_en text NOT NULL DEFAULT ''
  CHECK (title_en = '' OR char_length(title_en) BETWEEN 3 AND 200);
ALTER TABLE articles ADD COLUMN lead_en text NOT NULL DEFAULT ''
  CHECK (char_length(lead_en) <= 500);
ALTER TABLE articles ADD COLUMN body_en text NOT NULL DEFAULT ''
  CHECK (body_en = '' OR char_length(body_en) BETWEEN 10 AND 100000);

ALTER TABLE article_revisions ADD COLUMN title_en text NOT NULL DEFAULT '';
ALTER TABLE article_revisions ADD COLUMN lead_en text NOT NULL DEFAULT '';
ALTER TABLE article_revisions ADD COLUMN body_en text NOT NULL DEFAULT '';

ALTER TABLE viewer_users ADD COLUMN locale text NOT NULL DEFAULT 'ru'
  CHECK (locale IN ('ru', 'en'));

CREATE INDEX genres_name_en_trgm_idx ON genres USING gin (name_en gin_trgm_ops)
  WHERE name_en <> '';
CREATE INDEX studios_name_en_trgm_idx ON studios USING gin (name_en gin_trgm_ops)
  WHERE name_en <> '';
CREATE INDEX articles_pub_title_en_trgm_idx ON articles USING gin (title_en gin_trgm_ops)
  WHERE status = 'published' AND title_en <> '';

GRANT UPDATE (name_en) ON genres, studios TO goanime_app;
GRANT UPDATE (title_en) ON episodes TO goanime_app;
GRANT UPDATE (title_en, lead_en, body_en) ON articles TO goanime_app;
GRANT UPDATE (locale) ON viewer_users TO goanime_app;

-- +goose Down
REVOKE UPDATE (locale) ON viewer_users FROM goanime_app;
REVOKE UPDATE (title_en, lead_en, body_en) ON articles FROM goanime_app;
REVOKE UPDATE (title_en) ON episodes FROM goanime_app;
REVOKE UPDATE (name_en) ON genres, studios FROM goanime_app;
DROP INDEX IF EXISTS articles_pub_title_en_trgm_idx;
DROP INDEX IF EXISTS studios_name_en_trgm_idx;
DROP INDEX IF EXISTS genres_name_en_trgm_idx;
ALTER TABLE viewer_users DROP COLUMN locale;
ALTER TABLE article_revisions DROP COLUMN body_en;
ALTER TABLE article_revisions DROP COLUMN lead_en;
ALTER TABLE article_revisions DROP COLUMN title_en;
ALTER TABLE articles DROP COLUMN body_en;
ALTER TABLE articles DROP COLUMN lead_en;
ALTER TABLE articles DROP COLUMN title_en;
ALTER TABLE episodes DROP COLUMN title_en;
ALTER TABLE studios DROP COLUMN name_en;
ALTER TABLE genres DROP COLUMN name_en;
