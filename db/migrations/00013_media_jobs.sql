-- L2, этап 5: исходное видео эпизода и очередь задач media-worker (docs/adr/0011-media-queue-worker.md).
-- Роль goanime_worker создаёт scripts/db/roles.sql (до миграции). Права — только на две таблицы ниже.
-- +goose Up
CREATE TYPE media_job_state AS ENUM ('queued', 'processing', 'succeeded', 'failed', 'cancelled');

-- Исходник: один на эпизод; файл <storage_key> в APP_MEDIA_DIR/sources (вне web root, группа goanime-media).
CREATE TABLE media_sources (
  id          bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  episode_id  bigint NOT NULL UNIQUE REFERENCES episodes (id) ON DELETE CASCADE,
  storage_key text NOT NULL UNIQUE CHECK (storage_key ~ '^[0-9a-f]{32}$'),
  size_bytes  bigint NOT NULL CHECK (size_bytes > 0),
  container   text NOT NULL CHECK (container IN ('mp4', 'matroska')),
  probe       jsonb CHECK (probe IS NULL OR pg_column_size(probe) <= 8192),
  created_at  timestamptz NOT NULL DEFAULT now()
);

-- Очередь: захват FOR UPDATE SKIP LOCKED, аренда locked_until, backoff через run_after.
CREATE TABLE media_jobs (
  id           bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  kind         text NOT NULL CHECK (kind IN ('probe')),
  source_id    bigint NOT NULL REFERENCES media_sources (id) ON DELETE CASCADE,
  state        media_job_state NOT NULL DEFAULT 'queued',
  attempts     integer NOT NULL DEFAULT 0 CHECK (attempts >= 0),
  max_attempts integer NOT NULL DEFAULT 3 CHECK (max_attempts BETWEEN 1 AND 10),
  run_after    timestamptz NOT NULL DEFAULT now(),
  locked_by    text CHECK (length(locked_by) BETWEEN 1 AND 64),
  locked_until timestamptz,
  last_error   text CHECK (length(last_error) <= 500),
  created_at   timestamptz NOT NULL DEFAULT now(),
  updated_at   timestamptz NOT NULL DEFAULT now(),
  finished_at  timestamptz,
  CHECK (state <> 'processing' OR (locked_by IS NOT NULL AND locked_until IS NOT NULL))
);
-- Не больше одной активной задачи вида на исходник: повторная постановка не плодит дублей.
CREATE UNIQUE INDEX media_jobs_one_active_idx ON media_jobs (source_id, kind) WHERE state IN ('queued', 'processing');
CREATE INDEX media_jobs_ready_idx ON media_jobs (run_after, id) WHERE state = 'queued';
CREATE INDEX media_jobs_lease_idx ON media_jobs (locked_until) WHERE state = 'processing';
CREATE INDEX media_jobs_source_idx ON media_jobs (source_id, id DESC);
CREATE INDEX media_jobs_recent_idx ON media_jobs (updated_at DESC, id DESC);

REVOKE ALL ON media_sources, media_jobs FROM PUBLIC;
-- Приложение: просмотр, «Повторить»/«Отменить». Исходники создаёт/удаляет только bin/admin (владелец).
GRANT SELECT ON media_sources, media_jobs TO goanime_app;
GRANT UPDATE (state, attempts, run_after, last_error, updated_at, finished_at) ON media_jobs TO goanime_app;
-- Воркер: захват, аренда, завершение; у исходника — только путь и сводка проверки.
GRANT SELECT ON media_jobs TO goanime_worker;
GRANT UPDATE (state, attempts, run_after, locked_by, locked_until, last_error, updated_at, finished_at) ON media_jobs TO goanime_worker;
GRANT SELECT (id, storage_key, size_bytes, container) ON media_sources TO goanime_worker;
GRANT UPDATE (probe) ON media_sources TO goanime_worker;

-- +goose Down
DROP TABLE media_jobs;
DROP TABLE media_sources;
DROP TYPE media_job_state;
