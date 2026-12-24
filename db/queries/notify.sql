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

-- Уведомления на сайте (ADR 0092, флаг in_app_notifications):
-- постановка не зависит от подтверждения почты и отказа от писем; защита от дублей — dedupe_key.

-- name: DueInAppEpisodeReleases :many
SELECT r.episode_id, r.visible_at
FROM episode_notification_releases r
JOIN episodes e ON e.id = r.episode_id
JOIN anime a ON a.id = e.anime_id
WHERE r.inapp_enqueued_at IS NULL
  AND r.visible_at <= now()
  AND e.status = 'published' AND a.status = 'published'
  AND e.published_at IS NOT NULL AND e.published_at <= now()
ORDER BY r.visible_at, r.episode_id
LIMIT sqlc.arg(lim)
FOR UPDATE OF r SKIP LOCKED;

-- name: FanoutInAppEpisodeNotify :execrows
INSERT INTO viewer_notifications (user_id, kind, anime_id, episode_id, dedupe_key)
SELECT f.viewer_id, 'episode_published', e.anime_id, e.id,
       'ep:' || f.viewer_id::text || ':' || e.id::text
FROM anime_follows f
JOIN viewer_users u ON u.id = f.viewer_id
JOIN episodes e ON e.id = sqlc.arg(episode_id) AND e.anime_id = f.anime_id
JOIN anime a ON a.id = e.anime_id
WHERE u.disabled = false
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
ON CONFLICT (dedupe_key) DO NOTHING;

-- name: MarkInAppReleaseEnqueued :exec
UPDATE episode_notification_releases
SET inapp_enqueued_at = now()
WHERE episode_id = sqlc.arg(episode_id) AND inapp_enqueued_at IS NULL;

-- name: CountUnreadNotifications :one
SELECT count(*)::bigint FROM viewer_notifications
WHERE user_id = sqlc.arg(user_id) AND read_at IS NULL;

-- name: ListViewerNotifications :many
SELECT n.id, n.kind, n.read_at, n.created_at,
       COALESCE(a.slug, '') AS anime_slug,
       COALESCE(a.title, '') AS anime_title,
       COALESCE(a.title_en, '') AS anime_title_en,
       COALESCE(e.number, 0)::int AS episode_number,
       COALESCE(e.title, '') AS episode_title,
       COALESCE(e.title_en, '') AS episode_title_en,
       COALESCE(ar.slug, '') AS article_slug,
       COALESCE(ar.title, '') AS article_title,
       COALESCE(ar.status, '') AS article_status,
       n.comment_id, n.article_comment_id,
       COALESCE(ec.hidden_at IS NOT NULL OR ec.deleted_at IS NOT NULL, false)::bool AS comment_gone,
       COALESCE(ac.hidden_at IS NOT NULL OR ac.deleted_at IS NOT NULL, false)::bool AS article_comment_gone
FROM viewer_notifications n
LEFT JOIN anime a ON a.id = n.anime_id
LEFT JOIN episodes e ON e.id = n.episode_id
LEFT JOIN articles ar ON ar.id = n.article_id
LEFT JOIN episode_comments ec ON ec.id = n.comment_id
LEFT JOIN article_comments ac ON ac.id = n.article_comment_id
WHERE n.user_id = sqlc.arg(user_id)
ORDER BY n.created_at DESC, n.id DESC
LIMIT sqlc.arg(lim)::int OFFSET sqlc.arg(off)::int;

-- name: MarkNotificationRead :execrows
UPDATE viewer_notifications
SET read_at = now()
WHERE id = sqlc.arg(id) AND user_id = sqlc.arg(user_id) AND read_at IS NULL;

-- name: MarkAllNotificationsRead :execrows
UPDATE viewer_notifications
SET read_at = now()
WHERE user_id = sqlc.arg(user_id) AND read_at IS NULL;

-- Ответы на комментарии и решения модерации (ADR 0096). Условия отбора проверяются в самом INSERT:
-- не себе, получатель не заблокирован, автор ответа не скрыт получателем (при включённом user_mute).
-- Текст ответа не копируется.

-- name: InsertEpisodeCommentReplyNotification :execrows
INSERT INTO viewer_notifications (user_id, kind, anime_id, episode_id, comment_id, dedupe_key)
SELECT p.viewer_id, 'episode_comment_reply', e.anime_id, e.id, r.id, 'ecr:' || r.id::text
FROM episode_comments r
JOIN episode_comments p ON p.id = r.parent_id
JOIN episodes e ON e.id = r.episode_id
JOIN viewer_users u ON u.id = p.viewer_id
WHERE r.id = sqlc.arg(reply_id)
  AND r.viewer_id IS NOT NULL
  AND p.viewer_id IS NOT NULL
  AND p.viewer_id <> r.viewer_id
  AND u.disabled = false
  AND (NOT sqlc.arg(respect_mute)::bool OR NOT EXISTS (
    SELECT 1 FROM viewer_mutes m
    WHERE m.user_id = p.viewer_id AND m.muted_user_id = r.viewer_id
  ))
ON CONFLICT (dedupe_key) DO NOTHING;

-- name: InsertArticleCommentReplyNotification :execrows
INSERT INTO viewer_notifications (user_id, kind, article_id, article_comment_id, dedupe_key)
SELECT p.viewer_id, 'article_comment_reply', r.article_id, r.id, 'acr:' || r.id::text
FROM article_comments r
JOIN article_comments p ON p.id = r.parent_id
JOIN viewer_users u ON u.id = p.viewer_id
WHERE r.id = sqlc.arg(reply_id)
  AND r.viewer_id IS NOT NULL
  AND p.viewer_id IS NOT NULL
  AND p.viewer_id <> r.viewer_id
  AND u.disabled = false
  AND (NOT sqlc.arg(respect_mute)::bool OR NOT EXISTS (
    SELECT 1 FROM viewer_mutes m
    WHERE m.user_id = p.viewer_id AND m.muted_user_id = r.viewer_id
  ))
ON CONFLICT (dedupe_key) DO NOTHING;

-- Санкция вынесена или снята. Только структурированные ссылки; причина санкции читается зрителем в /account.
-- name: InsertSanctionNotification :execrows
INSERT INTO viewer_notifications (user_id, kind, sanction_id, dedupe_key)
SELECT s.viewer_id, sqlc.arg(kind)::text, s.id,
       CASE WHEN sqlc.arg(kind)::text = 'moderation_sanction' THEN 'san:' ELSE 'sanr:' END || s.id::text
FROM viewer_sanctions s
JOIN viewer_users u ON u.id = s.viewer_id
WHERE s.id = sqlc.arg(sanction_id)
  AND sqlc.arg(kind)::text IN ('moderation_sanction', 'moderation_sanction_revoked')
  AND u.disabled = false
ON CONFLICT (dedupe_key) DO NOTHING;

-- Решение по апелляции (удовлетворена / отклонена).
-- name: InsertAppealDecisionNotification :execrows
INSERT INTO viewer_notifications (user_id, kind, appeal_id, sanction_id, dedupe_key)
SELECT a.viewer_id,
       CASE WHEN a.status = 'approved' THEN 'moderation_appeal_approved' ELSE 'moderation_appeal_rejected' END,
       a.id, a.sanction_id, 'apl:' || a.id::text
FROM sanction_appeals a
JOIN viewer_users u ON u.id = a.viewer_id
WHERE a.id = sqlc.arg(appeal_id)
  AND a.status IN ('approved', 'rejected')
  AND u.disabled = false
ON CONFLICT (dedupe_key) DO NOTHING;
