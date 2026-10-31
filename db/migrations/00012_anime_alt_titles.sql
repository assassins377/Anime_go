-- +goose Up
-- «Другие названия» тайтла (оригинальное, английское, сокращения): по одному в строке, ищутся вместе с названием.
ALTER TABLE anime ADD COLUMN alt_titles text NOT NULL DEFAULT ''
  CHECK (length(alt_titles) <= 2600 AND alt_titles !~ '[\r\t]');

-- Перенос: раньше латинское название писалось в начало описания («Sousou no Frieren. Эльфийка…»).
-- Берётся только префикс без кириллицы и точек, 4–200 символов, за которым «. » и непустой текст.
UPDATE anime a SET alt_titles = m.r[1], synopsis = m.r[2]
FROM (SELECT id, regexp_match(synopsis, '^([A-Za-z0-9][^.А-Яа-яЁё\n]{3,199})\.\s+(\S.*)$') AS r FROM anime) m
WHERE m.id = a.id AND m.r IS NOT NULL AND a.alt_titles = '';

-- Поиск: строки названий с ведущим переводом строки — короткий запрос ищет начало любого названия ('%\nab%').
CREATE INDEX anime_pub_alt_titles_trgm_idx ON anime USING gin ((E'\n' || alt_titles) gin_trgm_ops) WHERE status = 'published';

-- Админка (ADR 0007): правка колонки рантайм-ролью; INSERT и SELECT уже на всю таблицу.
GRANT UPDATE (alt_titles) ON anime TO goanime_app;

-- +goose Down
REVOKE UPDATE (alt_titles) ON anime FROM goanime_app;
DROP INDEX IF EXISTS anime_pub_alt_titles_trgm_idx;
-- Первое название возвращается в начало описания (как до переноса), остальные теряются.
UPDATE anime SET synopsis = left(split_part(alt_titles, E'\n', 1) || '. ' || synopsis, 5000) WHERE alt_titles <> '';
ALTER TABLE anime DROP COLUMN alt_titles;
