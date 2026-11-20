-- L3: подписка на тайтл и очередь писем о новых сериях (ADR 0052).

-- name: FollowAnime :exec
INSERT INTO anime_follows (viewer_id, anime_id)
VALUES (sqlc.arg(viewer_id), sqlc.arg(anime_id))
ON CONFLICT (viewer_id, anime_id) DO NOTHING;

-- name: UnfollowAnime :execrows
DELETE FROM anime_follows
WHERE viewer_id = sqlc.arg(viewer_id) AND anime_id = sqlc.arg(anime_id);

-- name: AnimeFollowed :one
SELECT EXISTS(
  SELECT 1 FROM anime_follows
  WHERE viewer_id = sqlc.arg(viewer_id) AND anime_id = sqlc.arg(anime_id)
);

-- name: ListViewerFollows :many
SELECT a.id, a.slug, a.title, a.title_en, f.created_at
FROM anime_follows f
JOIN anime a ON a.id = f.anime_id
WHERE f.viewer_id = sqlc.arg(viewer_id)
ORDER BY f.created_at DESC, a.id DESC;

-- name: ViewerNotifyPrefs :one
SELECT (episode_notify_opt_out_at IS NOT NULL)::bool AS opted_out,
       (email_confirmed_at IS NOT NULL)::bool AS confirmed
FROM viewer_users
WHERE id = sqlc.arg(id);

-- name: OptOutEpisodeNotify :exec
UPDATE viewer_users
SET episode_notify_opt_out_at = COALESCE(episode_notify_opt_out_at, now())
WHERE id = sqlc.arg(id);

-- name: ClearEpisodeNotifyOptOut :exec
UPDATE viewer_users SET episode_notify_opt_out_at = NULL WHERE id = sqlc.arg(id);

-- name: RecordEpisodeRelease :exec
INSERT INTO episode_notification_releases (episode_id, visible_at)
SELECT e.id, COALESCE(e.published_at, now())
FROM episodes e
WHERE e.id = sqlc.arg(episode_id) AND e.status = 'published'
ON CONFLICT (episode_id) DO NOTHING;

-- name: DueEpisodeReleases :many
SELECT r.episode_id, r.visible_at
FROM episode_notification_releases r
JOIN episodes e ON e.id = r.episode_id
JOIN anime a ON a.id = e.anime_id
WHERE r.enqueued_at IS NULL
  AND r.visible_at <= now()
  AND e.status = 'published' AND a.status = 'published'
  AND e.published_at IS NOT NULL AND e.published_at <= now()
ORDER BY r.visible_at, r.episode_id
LIMIT sqlc.arg(lim)
FOR UPDATE OF r SKIP LOCKED;

-- name: FanoutEpisodeNotify :execrows
INSERT INTO episode_notification_jobs (viewer_id, episode_id)
SELECT f.viewer_id, sqlc.arg(episode_id)
FROM anime_follows f
JOIN viewer_users u ON u.id = f.viewer_id
JOIN episodes e ON e.id = sqlc.arg(episode_id) AND e.anime_id = f.anime_id
JOIN anime a ON a.id = e.anime_id
WHERE u.disabled = false
  AND u.email_confirmed_at IS NOT NULL
  AND u.episode_notify_opt_out_at IS NULL
  AND e.status = 'published' AND a.status = 'published'
  AND e.published_at IS NOT NULL AND e.published_at <= now()
  AND EXISTS (
    SELECT 1 FROM content_rights r
    WHERE r.anime_id = e.anime_id AND (r.episode_id IS NULL OR r.episode_id = e.id)
      AND r.state = 'approved' AND r.valid_from <= current_date
      AND (r.valid_until IS NULL OR r.valid_until >= current_date)
      AND 'stream' = ANY (string_to_array(r.uses, ','))
      AND r.territories = 'WW'
  )
ON CONFLICT (viewer_id, episode_id) DO NOTHING;

-- name: MarkReleaseEnqueued :exec
UPDATE episode_notification_releases
SET enqueued_at = now()
WHERE episode_id = sqlc.arg(episode_id) AND enqueued_at IS NULL;

-- name: ClaimNotifyJob :one
WITH next AS (
  SELECT id FROM episode_notification_jobs
  WHERE (state = 'queued' AND run_after <= now())
     OR (state = 'sending' AND updated_at < now() - interval '5 minutes')
  ORDER BY run_after, id
  LIMIT 1
  FOR UPDATE SKIP LOCKED
)
UPDATE episode_notification_jobs j
SET state = 'sending', attempts = j.attempts + 1, updated_at = now()
FROM next
WHERE j.id = next.id
RETURNING j.id, j.viewer_id, j.episode_id, j.attempts;

-- name: GetNotifyJobMail :one
SELECT j.id, j.viewer_id, j.episode_id, j.attempts,
       u.email, u.locale, u.disabled,
       (u.email_confirmed_at IS NOT NULL)::bool AS confirmed,
       (u.episode_notify_opt_out_at IS NOT NULL)::bool AS opted_out,
       e.number, e.title AS episode_title, e.title_en AS episode_title_en,
       e.status AS episode_status, e.published_at,
       a.id AS anime_id, a.slug, a.title AS anime_title, a.title_en AS anime_title_en,
       a.status AS anime_status,
       EXISTS(
         SELECT 1 FROM anime_follows f
         WHERE f.viewer_id = j.viewer_id AND f.anime_id = a.id
       ) AS following
FROM episode_notification_jobs j
JOIN viewer_users u ON u.id = j.viewer_id
JOIN episodes e ON e.id = j.episode_id
JOIN anime a ON a.id = e.anime_id
WHERE j.id = sqlc.arg(id);

-- name: EpisodeWatchableWW :one
SELECT EXISTS (
  SELECT 1
  FROM episodes e
  JOIN anime a ON a.id = e.anime_id
  WHERE e.id = sqlc.arg(episode_id)
    AND e.status = 'published' AND a.status = 'published'
    AND e.published_at IS NOT NULL AND e.published_at <= now()
    AND EXISTS (
      SELECT 1 FROM content_rights r
      WHERE r.anime_id = e.anime_id AND (r.episode_id IS NULL OR r.episode_id = e.id)
        AND r.state = 'approved' AND r.valid_from <= current_date
        AND (r.valid_until IS NULL OR r.valid_until >= current_date)
        AND 'stream' = ANY (string_to_array(r.uses, ','))
        AND r.territories = 'WW'
    )
);

-- name: FinishNotifyJobSent :exec
UPDATE episode_notification_jobs
SET state = 'sent', sent_at = now(), last_error = NULL,
    unsub_token_hash = sqlc.arg(unsub_token_hash), updated_at = now()
WHERE id = sqlc.arg(id) AND state = 'sending';

-- name: FinishNotifyJobSkipped :exec
UPDATE episode_notification_jobs
SET state = 'skipped', last_error = sqlc.arg(last_error), updated_at = now()
WHERE id = sqlc.arg(id) AND state = 'sending';

-- name: RetryNotifyJob :exec
UPDATE episode_notification_jobs
SET state = 'queued', run_after = sqlc.arg(run_after), last_error = sqlc.arg(last_error), updated_at = now()
WHERE id = sqlc.arg(id) AND state = 'sending';

-- name: FailNotifyJob :exec
UPDATE episode_notification_jobs
SET state = 'failed', last_error = sqlc.arg(last_error), updated_at = now()
WHERE id = sqlc.arg(id) AND state = 'sending';

-- name: LookupNotifyUnsub :one
SELECT j.id, j.viewer_id, e.anime_id, a.slug, a.title, a.title_en
FROM episode_notification_jobs j
JOIN episodes e ON e.id = j.episode_id
JOIN anime a ON a.id = e.anime_id
WHERE j.unsub_token_hash = sqlc.arg(token_hash) AND j.state = 'sent';

-- name: NotifyQueueStats :one
SELECT
  count(*) FILTER (WHERE state = 'queued')::bigint AS queued,
  count(*) FILTER (WHERE state = 'sending')::bigint AS sending,
  count(*) FILTER (WHERE state = 'failed')::bigint AS failed,
  count(*) FILTER (WHERE state = 'failed' AND updated_at > now() - interval '1 hour')::bigint AS failed_last_hour,
  COALESCE(EXTRACT(EPOCH FROM now() - min(run_after) FILTER (
    WHERE state IN ('queued', 'sending') AND run_after <= now()
  )), 0)::float8 AS oldest_ready_seconds
FROM episode_notification_jobs;
