-- Кадры на странице тайтла (ADR 0073): до 8 изображений 16:9, ключ файла — 32 hex.
-- Публичный показ — только при действующей записи прав тайтла со способом promo
-- (функция anime_frames_public_ok; не stream: симметрия с episode_rights_ok / ADR 0025).
-- +goose Up
CREATE TABLE anime_frames (
  id         bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  anime_id   bigint NOT NULL REFERENCES anime (id) ON DELETE CASCADE,
  position   smallint NOT NULL CHECK (position BETWEEN 1 AND 8),
  key        text NOT NULL CHECK (key ~ '^[0-9a-f]{32}$'),
  alt        text NOT NULL DEFAULT '' CHECK (length(alt) <= 200),
  created_at timestamptz NOT NULL DEFAULT now(),
  UNIQUE (anime_id, position) DEFERRABLE INITIALLY DEFERRED,
  UNIQUE (key)
);
CREATE INDEX anime_frames_anime_idx ON anime_frames (anime_id, position);

-- +goose StatementBegin
CREATE FUNCTION anime_frames_limit() RETURNS trigger
LANGUAGE plpgsql SET search_path = public, pg_temp AS $$
BEGIN
  IF (SELECT count(*) FROM anime_frames WHERE anime_id = NEW.anime_id) >= 8 THEN
    RAISE EXCEPTION 'не больше 8 кадров у тайтла' USING ERRCODE = 'check_violation';
  END IF;
  RETURN NEW;
END;
$$;
-- +goose StatementEnd

CREATE TRIGGER anime_frames_limit_trg
  BEFORE INSERT ON anime_frames
  FOR EACH ROW EXECUTE FUNCTION anime_frames_limit();

-- +goose StatementBegin
CREATE FUNCTION anime_frames_public_ok(p_anime_id bigint) RETURNS boolean
LANGUAGE sql STABLE SET search_path = public, pg_temp AS $$
  SELECT EXISTS (
    SELECT 1 FROM content_rights r
    WHERE r.anime_id = p_anime_id
      AND r.episode_id IS NULL
      AND r.state = 'approved'
      AND r.valid_from <= current_date
      AND (r.valid_until IS NULL OR r.valid_until >= current_date)
      AND 'promo' = ANY (string_to_array(r.uses, ',')))
$$;
-- +goose StatementEnd

REVOKE ALL ON anime_frames FROM PUBLIC;
REVOKE ALL ON FUNCTION anime_frames_limit() FROM PUBLIC;
REVOKE ALL ON FUNCTION anime_frames_public_ok(bigint) FROM PUBLIC;
GRANT SELECT, INSERT, UPDATE, DELETE ON anime_frames TO goanime_app;
GRANT EXECUTE ON FUNCTION anime_frames_public_ok(bigint) TO goanime_app;

-- +goose Down
DROP FUNCTION IF EXISTS anime_frames_public_ok(bigint);
DROP TRIGGER IF EXISTS anime_frames_limit_trg ON anime_frames;
DROP FUNCTION IF EXISTS anime_frames_limit();
DROP TABLE IF EXISTS anime_frames;
