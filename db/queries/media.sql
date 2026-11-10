-- L2, этап 5: исходники и очередь media-worker (ADR 0011).

-- Воркер (goanime_worker) ---------------------------------------------------

-- name: WorkerFailExpired :many
-- Аренда истекла, попытки исчерпаны: задача не берётся снова, а завершается ошибкой.
UPDATE media_jobs
SET state = 'failed', locked_by = NULL, locked_until = NULL, last_error = 'превышено время обработки',
    finished_at = now(), updated_at = now()
WHERE state = 'processing' AND locked_until < now() AND attempts >= max_attempts
RETURNING id;

-- name: WorkerClaim :one
-- Захват одной готовой задачи (или с истёкшей арендой); параллельные воркеры пропускают занятые строки.
WITH next AS (
  SELECT id FROM media_jobs
  WHERE (state = 'queued' AND run_after <= now())
     OR (state = 'processing' AND locked_until < now())
  ORDER BY run_after, id
  LIMIT 1
  FOR UPDATE SKIP LOCKED
)
UPDATE media_jobs j
SET state = 'processing', attempts = j.attempts + 1, locked_by = sqlc.arg(worker),
    locked_until = now() + sqlc.arg(lease_seconds)::int * interval '1 second', updated_at = now()
FROM next
WHERE j.id = next.id
RETURNING j.id, j.kind, j.source_id, j.attempts, j.max_attempts;

-- name: WorkerExtend :execrows
UPDATE media_jobs
SET locked_until = now() + sqlc.arg(lease_seconds)::int * interval '1 second', updated_at = now()
WHERE id = sqlc.arg(id) AND locked_by = sqlc.arg(worker) AND state = 'processing';

-- name: WorkerSucceed :execrows
UPDATE media_jobs
SET state = 'succeeded', locked_by = NULL, locked_until = NULL, last_error = NULL, finished_at = now(), updated_at = now()
WHERE id = sqlc.arg(id) AND locked_by = sqlc.arg(worker) AND state = 'processing';

-- name: WorkerRetryLater :execrows
UPDATE media_jobs
SET state = 'queued', locked_by = NULL, locked_until = NULL, last_error = sqlc.arg(error),
    run_after = now() + sqlc.arg(delay_seconds)::int * interval '1 second', updated_at = now()
WHERE id = sqlc.arg(id) AND locked_by = sqlc.arg(worker) AND state = 'processing';

-- name: WorkerFail :execrows
UPDATE media_jobs
SET state = 'failed', locked_by = NULL, locked_until = NULL, last_error = sqlc.arg(error), finished_at = now(), updated_at = now()
WHERE id = sqlc.arg(id) AND locked_by = sqlc.arg(worker) AND state = 'processing';

-- name: WorkerGetSource :one
SELECT id, storage_key, size_bytes, container, hls_key FROM media_sources WHERE id = $1;

-- name: WorkerSetProbe :execrows
UPDATE media_sources SET probe = sqlc.arg(probe) WHERE id = sqlc.arg(id);

-- name: WorkerSetHLS :execrows
-- Результат HLS (ADR 0012): прежний каталог удаляется воркером после фиксации.
UPDATE media_sources SET hls_key = sqlc.arg(hls_key), hls_profiles = sqlc.arg(profiles), hls_bytes = sqlc.arg(bytes), hls_at = now()
WHERE id = sqlc.arg(id);

-- name: WorkerEnqueueHLS :one
-- Постановка HLS после успешной проверки (функция владельца схемы; 0 — уже в очереди или проверка не прошла).
SELECT COALESCE(media_enqueue_hls(sqlc.arg(source_id)::bigint), 0)::bigint AS id;

-- Админка (goanime_app) -----------------------------------------------------

-- Просмотр (goanime_app, ADR 0013) -----------------------------------------

-- name: PlayableHLS :one
-- Ключ готового HLS: эпизод и тайтл опубликованы, HLS собран, права действуют в стране зрителя.
-- country — ISO 3166-1 alpha-2 из локальной GeoIP-базы или '' (неизвестна: только права WW). Иначе — нет строки (404).
SELECT s.hls_key::text AS hls_key
FROM episodes e
JOIN anime a ON a.id = e.anime_id
JOIN media_sources s ON s.episode_id = e.id
WHERE e.id = sqlc.arg(episode_id) AND e.status = 'published' AND a.status = 'published' AND s.hls_key IS NOT NULL
  AND EXISTS ( -- права действуют и покрывают страну зрителя или весь мир (ADR 0015, ADR 0022)
    SELECT 1 FROM content_rights r
    WHERE r.anime_id = e.anime_id AND (r.episode_id IS NULL OR r.episode_id = e.id)
      AND r.state = 'approved' AND r.valid_from <= current_date AND (r.valid_until IS NULL OR r.valid_until >= current_date)
      AND 'stream' = ANY (string_to_array(r.uses, ',')) -- способ stream обязателен (ADR 0025)
      AND (r.territories = 'WW'
           OR (sqlc.arg(country)::text ~ '^[A-Z]{2}$' AND sqlc.arg(country)::text NOT IN ('WW', 'XX', 'ZZ', 'EU', 'AP', 'UN', 'QO') -- как geoip.Code
               AND sqlc.arg(country)::text = ANY (string_to_array(r.territories, ',')))));

-- name: AdminListMediaJobs :many
SELECT j.id, j.kind, j.state, j.attempts, j.max_attempts, j.last_error, j.created_at, j.updated_at,
       e.id AS episode_id, e.number AS episode_number, a.id AS anime_id, a.title AS anime_title
FROM media_jobs j
JOIN media_sources s ON s.id = j.source_id
JOIN episodes e ON e.id = s.episode_id
JOIN anime a ON a.id = e.anime_id
WHERE sqlc.arg(only_failed)::bool = false OR j.state = 'failed'
ORDER BY j.updated_at DESC, j.id DESC
LIMIT 100;

-- name: AdminEpisodeSource :one
-- Исходник эпизода и его последняя задача.
SELECT s.id, s.size_bytes, s.container, s.probe, s.created_at, s.hls_profiles, s.hls_bytes, s.hls_at,
       COALESCE(j.id, 0)::bigint AS job_id, COALESCE(j.kind, '')::text AS job_kind, COALESCE(j.state::text, '')::text AS job_state,
       COALESCE(j.attempts, 0)::int AS job_attempts, COALESCE(j.max_attempts, 0)::int AS job_max_attempts,
       j.last_error AS job_error, j.updated_at AS job_updated_at
FROM media_sources s
LEFT JOIN LATERAL (
  SELECT id, kind, state, attempts, max_attempts, last_error, updated_at
  FROM media_jobs WHERE source_id = s.id ORDER BY id DESC LIMIT 1
) j ON true
WHERE s.episode_id = $1;

-- name: AdminGetMediaJob :one
SELECT j.id, j.kind, j.state, s.episode_id
FROM media_jobs j JOIN media_sources s ON s.id = j.source_id
WHERE j.id = $1
FOR UPDATE OF j;

-- name: AdminRetryMediaJob :execrows
UPDATE media_jobs
SET state = 'queued', attempts = 0, run_after = now(), last_error = NULL, finished_at = NULL, updated_at = now()
WHERE id = $1 AND state IN ('failed', 'cancelled');

-- name: AdminCancelMediaJob :execrows
UPDATE media_jobs
SET state = 'cancelled', finished_at = now(), updated_at = now()
WHERE id = $1 AND state IN ('queued', 'processing');

-- bin/admin media-import (goanime_migrator, владелец) ------------------------

-- name: MediaSourceByEpisode :one
SELECT id, storage_key FROM media_sources WHERE episode_id = $1 FOR UPDATE;

-- name: MediaDeleteSource :exec
DELETE FROM media_sources WHERE id = $1;

-- name: MediaInsertSource :one
INSERT INTO media_sources (episode_id, storage_key, size_bytes, container)
VALUES ($1, $2, $3, $4)
RETURNING id;

-- name: MediaInsertJob :one
INSERT INTO media_jobs (kind, source_id) VALUES ($1, $2) RETURNING id;

-- name: MediaEpisodeExists :one
SELECT e.id, e.number, a.slug FROM episodes e JOIN anime a ON a.id = e.anime_id WHERE e.id = $1;
