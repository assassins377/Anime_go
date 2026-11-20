-- L3: письма о новых сериях (docs/adr/0052-episode-notifications.md, флаг — ADR 0053).
-- Подписка на тайтл, очередь рассылки, фиксация момента публичности, отказ от писем,
-- сброс подтверждения при смене адреса. Задним числом старые серии не рассылаются.
-- +goose Up
CREATE TABLE anime_follows (
  viewer_id  bigint NOT NULL REFERENCES viewer_users (id) ON DELETE CASCADE,
  anime_id   bigint NOT NULL REFERENCES anime (id) ON DELETE CASCADE,
  created_at timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY (viewer_id, anime_id)
);
CREATE INDEX anime_follows_anime_id_idx ON anime_follows (anime_id);

CREATE TABLE episode_notification_releases (
  episode_id  bigint PRIMARY KEY REFERENCES episodes (id) ON DELETE CASCADE,
  visible_at  timestamptz NOT NULL,
  enqueued_at timestamptz
);
CREATE INDEX episode_notification_releases_due_idx
  ON episode_notification_releases (visible_at) WHERE enqueued_at IS NULL;

CREATE TABLE episode_notification_jobs (
  id               bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  viewer_id        bigint NOT NULL REFERENCES viewer_users (id) ON DELETE CASCADE,
  episode_id       bigint NOT NULL REFERENCES episodes (id) ON DELETE CASCADE,
  state            text NOT NULL DEFAULT 'queued'
                   CHECK (state IN ('queued', 'sending', 'sent', 'failed', 'skipped')),
  attempts         integer NOT NULL DEFAULT 0 CHECK (attempts >= 0),
  run_after        timestamptz NOT NULL DEFAULT now(),
  last_error       text,
  unsub_token_hash bytea CHECK (unsub_token_hash IS NULL OR length(unsub_token_hash) = 32),
  sent_at          timestamptz,
  created_at       timestamptz NOT NULL DEFAULT now(),
  updated_at       timestamptz NOT NULL DEFAULT now(),
  UNIQUE (viewer_id, episode_id)
);
CREATE INDEX episode_notification_jobs_ready_idx
  ON episode_notification_jobs (run_after, id) WHERE state IN ('queued', 'sending');
CREATE UNIQUE INDEX episode_notification_jobs_unsub_hash_idx
  ON episode_notification_jobs (unsub_token_hash) WHERE unsub_token_hash IS NOT NULL;

ALTER TABLE viewer_users ADD COLUMN episode_notify_opt_out_at timestamptz;

-- +goose StatementBegin
CREATE FUNCTION viewer_users_email_unconfirm() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
  IF NEW.email IS DISTINCT FROM OLD.email THEN
    NEW.email_confirmed_at := NULL;
  END IF;
  RETURN NEW;
END $$;
-- +goose StatementEnd
CREATE TRIGGER viewer_users_email_unconfirm
  BEFORE UPDATE OF email ON viewer_users
  FOR EACH ROW EXECUTE FUNCTION viewer_users_email_unconfirm();

REVOKE ALL ON anime_follows, episode_notification_releases, episode_notification_jobs FROM PUBLIC;
GRANT SELECT, INSERT, DELETE ON anime_follows TO goanime_app;
GRANT SELECT, INSERT ON episode_notification_releases TO goanime_app;
GRANT UPDATE (enqueued_at) ON episode_notification_releases TO goanime_app;
GRANT SELECT, INSERT ON episode_notification_jobs TO goanime_app;
GRANT UPDATE (state, attempts, run_after, last_error, unsub_token_hash, sent_at, updated_at)
  ON episode_notification_jobs TO goanime_app;
GRANT UPDATE (episode_notify_opt_out_at) ON viewer_users TO goanime_app;

-- +goose Down
DROP TRIGGER IF EXISTS viewer_users_email_unconfirm ON viewer_users;
DROP FUNCTION IF EXISTS viewer_users_email_unconfirm();
ALTER TABLE viewer_users DROP COLUMN IF EXISTS episode_notify_opt_out_at;
DROP TABLE IF EXISTS episode_notification_jobs;
DROP TABLE IF EXISTS episode_notification_releases;
DROP TABLE IF EXISTS anime_follows;
