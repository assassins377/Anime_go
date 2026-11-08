-- L3, этап 7: метрики очереди media-worker (ADR 0024). Только агрегаты, без идентификаторов и текстов ошибок.

-- name: MediaQueueStats :one
SELECT
  count(*) FILTER (WHERE state = 'queued')::bigint AS queued,
  count(*) FILTER (WHERE state = 'processing')::bigint AS processing,
  count(*) FILTER (WHERE state = 'processing' AND locked_until < now())::bigint AS expired_leases,
  count(*) FILTER (WHERE state = 'failed' AND finished_at > now() - interval '1 hour')::bigint AS failed_last_hour,
  COALESCE(EXTRACT(EPOCH FROM now() - min(run_after) FILTER (WHERE state = 'queued' AND run_after <= now())), 0)::float8 AS oldest_ready_seconds
FROM media_jobs;
