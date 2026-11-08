-- +goose Up
-- L3 security review (ADR 0025): действующие права на эпизод требуют способа использования stream.
-- Запись только с download/promo больше не разрешает публикацию эпизода и выдачу HLS (fail-closed).
-- Значение по умолчанию uses = 'stream', поэтому записи, созданные без явного выбора, не меняются.
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION episode_rights_ok(p_episode bigint) RETURNS boolean
LANGUAGE sql STABLE SET search_path = public, pg_temp AS $$
  SELECT EXISTS (
    SELECT 1 FROM content_rights r JOIN episodes e ON e.id = p_episode AND r.anime_id = e.anime_id
    WHERE (r.episode_id IS NULL OR r.episode_id = e.id)
      AND r.state = 'approved' AND r.valid_from <= current_date
      AND (r.valid_until IS NULL OR r.valid_until >= current_date)
      AND 'stream' = ANY (string_to_array(r.uses, ',')))
$$;
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION episode_rights_ok(p_episode bigint) RETURNS boolean
LANGUAGE sql STABLE SET search_path = public, pg_temp AS $$
  SELECT EXISTS (
    SELECT 1 FROM content_rights r JOIN episodes e ON e.id = p_episode AND r.anime_id = e.anime_id
    WHERE (r.episode_id IS NULL OR r.episode_id = e.id)
      AND r.state = 'approved' AND r.valid_from <= current_date
      AND (r.valid_until IS NULL OR r.valid_until >= current_date))
$$;
-- +goose StatementEnd
