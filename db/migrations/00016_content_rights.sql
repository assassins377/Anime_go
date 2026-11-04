-- L2: записи прав на материал (docs/adr/0015-content-rights-records.md, docs/spec/content-rights.md).
-- Запись относится к тайтлу целиком (episode_id IS NULL) или к одному эпизоду. Публикация эпизода и
-- выдача HLS разрешены, только если есть действующая запись: state = 'approved' и сегодня в
-- [valid_from, valid_until]. Истечение срока — вычисляемое состояние (expired), отдельного UPDATE не нужно.
-- Записи не правятся и не удаляются рантаймом: исправление — отзыв (revoked) и новая запись.
-- Изменения пишутся в admin_audit_log в той же транзакции (internal/manage/rights.go).
-- +goose Up
ALTER TABLE episodes ADD CONSTRAINT episodes_id_anime_key UNIQUE (id, anime_id);

CREATE TABLE content_rights (
  id             bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  anime_id       bigint NOT NULL REFERENCES anime (id) ON DELETE CASCADE,
  episode_id     bigint,
  basis          text NOT NULL CHECK (basis IN ('own', 'licensed')),
  holder         text NOT NULL CHECK (length(holder) BETWEEN 1 AND 256),
  contract_ref   text NOT NULL CHECK (length(contract_ref) BETWEEN 1 AND 256),
  territories    text NOT NULL CHECK (territories ~ '^(WW|[A-Z]{2}(,[A-Z]{2}){0,49})$'),
  uses           text NOT NULL DEFAULT 'stream' CHECK (uses ~ '^(stream|download|promo)(,(stream|download|promo)){0,2}$'),
  valid_from     date NOT NULL,
  valid_until    date,
  state          text NOT NULL DEFAULT 'pending' CHECK (state IN ('pending', 'approved', 'revoked', 'rejected')),
  note           text NOT NULL DEFAULT '' CHECK (length(note) <= 1000),
  state_reason   text NOT NULL DEFAULT '' CHECK (length(state_reason) <= 500),
  created_by     bigint,
  created_at     timestamptz NOT NULL DEFAULT now(),
  updated_at     timestamptz NOT NULL DEFAULT now(),
  CHECK (valid_until IS NULL OR valid_until >= valid_from),
  -- Эпизод должен принадлежать тому же тайтлу.
  FOREIGN KEY (episode_id, anime_id) REFERENCES episodes (id, anime_id) ON DELETE CASCADE
);
CREATE INDEX content_rights_anime_idx ON content_rights (anime_id, id DESC);
CREATE INDEX content_rights_episode_idx ON content_rights (episode_id) WHERE episode_id IS NOT NULL;

-- Действующие права на эпизод: своя запись или запись на весь тайтл.
-- +goose StatementBegin
CREATE FUNCTION episode_rights_ok(p_episode bigint) RETURNS boolean
LANGUAGE sql STABLE SET search_path = public, pg_temp AS $$
  SELECT EXISTS (
    SELECT 1 FROM content_rights r JOIN episodes e ON e.id = p_episode AND r.anime_id = e.anime_id
    WHERE (r.episode_id IS NULL OR r.episode_id = e.id)
      AND r.state = 'approved' AND r.valid_from <= current_date
      AND (r.valid_until IS NULL OR r.valid_until >= current_date))
$$;
-- +goose StatementEnd

REVOKE ALL ON content_rights FROM PUBLIC;
REVOKE ALL ON FUNCTION episode_rights_ok(bigint) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION episode_rights_ok(bigint) TO goanime_app;
GRANT SELECT, INSERT ON content_rights TO goanime_app;
GRANT UPDATE (state, state_reason, updated_at) ON content_rights TO goanime_app;

-- +goose Down
DROP FUNCTION episode_rights_ok(bigint);
DROP TABLE content_rights;
ALTER TABLE episodes DROP CONSTRAINT episodes_id_anime_key;
