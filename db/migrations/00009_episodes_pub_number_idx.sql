-- +goose Up
-- Соседние эпизоды (GetEpisodeNeighbours): prev/next — один шаг по индексу (ORDER BY number DESC/ASC LIMIT 1)
-- только среди опубликованных. Уникальный (anime_id, number) содержит и черновики; частичный индекс меньше
-- и не требует фильтрации по status. Владелец — мигратор (как и таблица); goanime_app прав не получает.
CREATE INDEX episodes_pub_number_idx ON episodes (anime_id, number) WHERE status = 'published';

-- +goose Down
DROP INDEX IF EXISTS episodes_pub_number_idx;
