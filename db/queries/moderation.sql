-- Комментарии к сериям, жалобы, санкции и апелляции (ADR 0036).
-- Права на просмотр/запись комментария — как у PlayableHLS: опубликованные тайтл и серия,
-- действующие права stream на страну зрителя или WW (ADR 0015, 0022, 0025). HLS-файл не требуется.

-- name: GetEpisodeForComments :one
SELECT e.id, e.number, a.id AS anime_id, a.slug AS anime_slug, a.title AS anime_title
FROM episodes e
JOIN anime a ON a.id = e.anime_id
WHERE a.slug = sqlc.arg(slug) AND e.number = sqlc.arg(number)
  AND e.status = 'published' AND a.status = 'published'
  AND EXISTS (
    SELECT 1 FROM content_rights r
    WHERE r.anime_id = e.anime_id AND (r.episode_id IS NULL OR r.episode_id = e.id)
      AND r.state = 'approved' AND r.valid_from <= current_date AND (r.valid_until IS NULL OR r.valid_until >= current_date)
      AND 'stream' = ANY (string_to_array(r.uses, ','))
      AND (r.territories = 'WW'
           OR (sqlc.arg(country)::text ~ '^[A-Z]{2}$' AND sqlc.arg(country)::text NOT IN ('WW', 'XX', 'ZZ', 'EU', 'AP', 'UN', 'QO')
               AND sqlc.arg(country)::text = ANY (string_to_array(r.territories, ',')))));

-- name: ListEpisodeComments :many
SELECT c.id, c.parent_id, c.body, c.created_at, c.edited_at, c.viewer_id,
       COALESCE(v.nickname, '') AS nickname
FROM episode_comments c
LEFT JOIN viewer_users v ON v.id = c.viewer_id AND v.disabled = false
WHERE c.episode_id = $1 AND c.hidden_at IS NULL AND c.deleted_at IS NULL
ORDER BY c.id;

-- name: InsertEpisodeComment :one
INSERT INTO episode_comments (episode_id, viewer_id, parent_id, body)
VALUES ($1, $2, $3, $4)
RETURNING id, created_at;

-- name: GetEpisodeComment :one
SELECT id, episode_id, viewer_id, parent_id, body, hidden_at, deleted_at, created_at, edited_at
FROM episode_comments WHERE id = $1;

-- name: UpdateEpisodeCommentBody :execrows
UPDATE episode_comments
SET body = $2, updated_at = now(), edited_at = now()
WHERE id = $1 AND viewer_id = $3 AND hidden_at IS NULL AND deleted_at IS NULL
  AND created_at >= now() - interval '15 minutes';

-- name: SoftDeleteOwnEpisodeComment :execrows
UPDATE episode_comments
SET deleted_at = now(), updated_at = now()
WHERE id = $1 AND viewer_id = $2 AND deleted_at IS NULL;

-- name: InsertCommentReport :one
INSERT INTO comment_reports (target_kind, target_id, reporter_id, reason, details)
VALUES ($1, $2, $3, $4, $5)
RETURNING id, created_at;

-- name: GetOpenCommentReport :one
SELECT id FROM comment_reports
WHERE reporter_id = $1 AND target_kind = $2 AND target_id = $3 AND status = 'open';

-- name: ListCommentReports :many
-- before: старше (id <), after: новее (id >), 0 — без границы. При after сортировка ASC, вызывающий разворачивает.
SELECT r.id, r.target_kind, r.target_id, r.reason, r.details, r.status, r.note, r.created_at,
       r.handled_at, r.reporter_id, COALESCE(v.nickname, '') AS reporter_name,
       r.handled_by, COALESCE(h.username, '') AS handler_name,
       COALESCE(ec.body, ac.body, '') AS body,
       COALESCE(an.slug, '') AS episode_slug, COALESCE(e.number, 0) AS episode_number,
       COALESCE(an.title, '') AS anime_title,
       COALESCE(art.slug, '') AS article_slug, COALESCE(art.title, '') AS article_title,
       COALESCE(ae.nickname, aa.nickname, '') AS author_name,
       COALESCE(ec.viewer_id, ac.viewer_id) AS author_id
FROM comment_reports r

LEFT JOIN viewer_users v ON v.id = r.reporter_id
LEFT JOIN admin_users h ON h.id = r.handled_by
LEFT JOIN episode_comments ec ON r.target_kind = 'episode_comment' AND ec.id = r.target_id
LEFT JOIN episodes e ON e.id = ec.episode_id
LEFT JOIN anime an ON an.id = e.anime_id
LEFT JOIN article_comments ac ON r.target_kind = 'article_comment' AND ac.id = r.target_id
LEFT JOIN articles art ON art.id = ac.article_id
LEFT JOIN viewer_users ae ON ae.id = ec.viewer_id
LEFT JOIN viewer_users aa ON aa.id = ac.viewer_id
WHERE (sqlc.arg(status)::text = '' OR r.status = sqlc.arg(status)::text)
  AND (sqlc.arg(before)::bigint = 0 OR r.id < sqlc.arg(before)::bigint)
  AND (sqlc.arg(after)::bigint = 0 OR r.id > sqlc.arg(after)::bigint)
ORDER BY CASE WHEN sqlc.arg(after)::bigint <> 0 THEN r.id END ASC,
         CASE WHEN sqlc.arg(after)::bigint = 0 THEN r.id END DESC
LIMIT sqlc.arg(lim);

-- name: GetCommentReport :one
SELECT r.id, r.target_kind, r.target_id, r.reason, r.details, r.status, r.note, r.created_at,
       r.handled_at, r.reporter_id, COALESCE(v.nickname, '') AS reporter_name,
       r.handled_by, COALESCE(h.username, '') AS handler_name,
       COALESCE(ec.body, ac.body, '') AS body,
       COALESCE(an.slug, '') AS episode_slug, COALESCE(e.number, 0) AS episode_number,
       COALESCE(an.title, '') AS anime_title,
       COALESCE(art.slug, '') AS article_slug, COALESCE(art.title, '') AS article_title,
       COALESCE(ae.nickname, aa.nickname, '') AS author_name,
       COALESCE(ec.viewer_id, ac.viewer_id) AS author_id
FROM comment_reports r

LEFT JOIN viewer_users v ON v.id = r.reporter_id
LEFT JOIN admin_users h ON h.id = r.handled_by
LEFT JOIN episode_comments ec ON r.target_kind = 'episode_comment' AND ec.id = r.target_id
LEFT JOIN episodes e ON e.id = ec.episode_id
LEFT JOIN anime an ON an.id = e.anime_id
LEFT JOIN article_comments ac ON r.target_kind = 'article_comment' AND ac.id = r.target_id
LEFT JOIN articles art ON art.id = ac.article_id
LEFT JOIN viewer_users ae ON ae.id = ec.viewer_id
LEFT JOIN viewer_users aa ON aa.id = ac.viewer_id
WHERE r.id = $1;

-- name: ResolveCommentReport :execrows
UPDATE comment_reports
SET status = sqlc.arg(status), handled_by = sqlc.arg(handled_by), handled_at = now(), note = sqlc.arg(note)
WHERE id = sqlc.arg(id) AND status = 'open';

-- name: AdminListEpisodeComments :many
SELECT c.id, c.episode_id, e.number AS episode_number, a.slug AS anime_slug, a.title AS anime_title,
       c.viewer_id, COALESCE(v.nickname, '') AS nickname, c.parent_id, c.body,
       c.hidden_at, c.deleted_at, c.created_at,
       EXISTS (
         SELECT 1 FROM comment_reports r
         WHERE r.target_kind = 'episode_comment' AND r.target_id = c.id AND r.status = 'open'
       ) AS reported
FROM episode_comments c
JOIN episodes e ON e.id = c.episode_id
JOIN anime a ON a.id = e.anime_id
LEFT JOIN viewer_users v ON v.id = c.viewer_id
WHERE (sqlc.arg(filter)::text = '' OR
       (sqlc.arg(filter)::text = 'reported' AND EXISTS (
         SELECT 1 FROM comment_reports r
         WHERE r.target_kind = 'episode_comment' AND r.target_id = c.id AND r.status = 'open')) OR
       (sqlc.arg(filter)::text = 'hidden' AND c.hidden_at IS NOT NULL AND c.deleted_at IS NULL) OR
       (sqlc.arg(filter)::text = 'deleted' AND c.deleted_at IS NOT NULL) OR
       (sqlc.arg(filter)::text = 'visible' AND c.hidden_at IS NULL AND c.deleted_at IS NULL))
  AND (sqlc.arg(before)::bigint = 0 OR c.id < sqlc.arg(before)::bigint)
  AND (sqlc.arg(after)::bigint = 0 OR c.id > sqlc.arg(after)::bigint)
ORDER BY CASE WHEN sqlc.arg(after)::bigint <> 0 THEN c.id END ASC,
         CASE WHEN sqlc.arg(after)::bigint = 0 THEN c.id END DESC
LIMIT sqlc.arg(lim);

-- name: AdminHideEpisodeComment :execrows
UPDATE episode_comments
SET hidden_at = now(), hidden_by = $2, updated_at = now()
WHERE id = $1 AND hidden_at IS NULL AND deleted_at IS NULL;

-- name: AdminUnhideEpisodeComment :execrows
UPDATE episode_comments
SET hidden_at = NULL, hidden_by = NULL, updated_at = now()
WHERE id = $1 AND hidden_at IS NOT NULL AND deleted_at IS NULL;

-- name: AdminDeleteEpisodeComment :execrows
UPDATE episode_comments
SET deleted_at = now(), updated_at = now()
WHERE id = $1 AND deleted_at IS NULL;

-- name: ListActiveViewerSanctions :many
SELECT id, viewer_id, kind, reason, starts_at, ends_at, issued_by, created_at
FROM viewer_sanctions
WHERE viewer_id = $1
  AND revoked_at IS NULL
  AND starts_at <= now()
  AND (ends_at IS NULL OR ends_at > now())
ORDER BY id;

-- name: HasActiveViewerSanction :one
SELECT EXISTS (
  SELECT 1 FROM viewer_sanctions
  WHERE viewer_id = sqlc.arg(viewer_id)
    AND kind = sqlc.arg(kind)
    AND revoked_at IS NULL
    AND starts_at <= now()
    AND (ends_at IS NULL OR ends_at > now())
)::bool AS ok;

-- name: InsertViewerSanction :one
INSERT INTO viewer_sanctions (viewer_id, kind, reason, starts_at, ends_at, issued_by)
VALUES ($1, $2, $3, now(), $4, $5)
RETURNING id, created_at, starts_at;

-- name: GetViewerSanction :one
SELECT s.id, s.viewer_id, COALESCE(v.nickname, '') AS nickname, s.kind, s.reason,
       s.starts_at, s.ends_at, s.issued_by, COALESCE(i.username, '') AS issuer_name,
       s.revoked_at, s.revoked_by, COALESCE(r.username, '') AS revoker_name, s.revoke_reason, s.created_at
FROM viewer_sanctions s
LEFT JOIN viewer_users v ON v.id = s.viewer_id
LEFT JOIN admin_users i ON i.id = s.issued_by
LEFT JOIN admin_users r ON r.id = s.revoked_by
WHERE s.id = $1;

-- name: ListViewerSanctions :many
SELECT s.id, s.viewer_id, COALESCE(v.nickname, '') AS nickname, s.kind, s.reason,
       s.starts_at, s.ends_at, s.issued_by, COALESCE(i.username, '') AS issuer_name,
       s.revoked_at, s.created_at,
       (s.revoked_at IS NULL AND s.starts_at <= now() AND (s.ends_at IS NULL OR s.ends_at > now())) AS active
FROM viewer_sanctions s
LEFT JOIN viewer_users v ON v.id = s.viewer_id
LEFT JOIN admin_users i ON i.id = s.issued_by
WHERE (sqlc.arg(viewer_id)::bigint = 0 OR s.viewer_id = sqlc.arg(viewer_id)::bigint)
  AND (sqlc.arg(only_active)::bool = false OR (
        s.revoked_at IS NULL AND s.starts_at <= now() AND (s.ends_at IS NULL OR s.ends_at > now())))
  AND (sqlc.arg(before)::bigint = 0 OR s.id < sqlc.arg(before)::bigint)
  AND (sqlc.arg(after)::bigint = 0 OR s.id > sqlc.arg(after)::bigint)
ORDER BY CASE WHEN sqlc.arg(after)::bigint <> 0 THEN s.id END ASC,
         CASE WHEN sqlc.arg(after)::bigint = 0 THEN s.id END DESC
LIMIT sqlc.arg(lim);

-- name: RevokeViewerSanction :execrows
UPDATE viewer_sanctions
SET revoked_at = now(), revoked_by = sqlc.arg(revoked_by), revoke_reason = sqlc.arg(revoke_reason)
WHERE id = sqlc.arg(id) AND revoked_at IS NULL;

-- name: InsertSanctionAppeal :one
INSERT INTO sanction_appeals (sanction_id, viewer_id, body)
VALUES ($1, $2, $3)
RETURNING id, created_at;

-- name: GetSanctionAppealBySanction :one
SELECT id, sanction_id, viewer_id, body, status, decided_by, decided_at, note, created_at
FROM sanction_appeals WHERE sanction_id = $1;

-- name: ListSanctionAppeals :many
SELECT a.id, a.sanction_id, a.viewer_id, COALESCE(v.nickname, '') AS nickname,
       a.body, a.status, a.note, a.created_at, a.decided_at,
       a.decided_by, COALESCE(d.username, '') AS decider_name,
       s.kind, s.reason AS sanction_reason, s.ends_at, s.issued_by
FROM sanction_appeals a
JOIN viewer_sanctions s ON s.id = a.sanction_id
LEFT JOIN viewer_users v ON v.id = a.viewer_id
LEFT JOIN admin_users d ON d.id = a.decided_by
WHERE (sqlc.arg(status)::text = '' OR a.status = sqlc.arg(status)::text)
  AND (sqlc.arg(before)::bigint = 0 OR a.id < sqlc.arg(before)::bigint)
  AND (sqlc.arg(after)::bigint = 0 OR a.id > sqlc.arg(after)::bigint)
ORDER BY CASE WHEN sqlc.arg(after)::bigint <> 0 THEN a.id END ASC,
         CASE WHEN sqlc.arg(after)::bigint = 0 THEN a.id END DESC
LIMIT sqlc.arg(lim);

-- name: GetSanctionAppeal :one
SELECT a.id, a.sanction_id, a.viewer_id, COALESCE(v.nickname, '') AS nickname,
       a.body, a.status, a.note, a.created_at, a.decided_at,
       a.decided_by, COALESCE(d.username, '') AS decider_name,
       s.kind, s.reason AS sanction_reason, s.ends_at, s.issued_by, s.revoked_at
FROM sanction_appeals a
JOIN viewer_sanctions s ON s.id = a.sanction_id
LEFT JOIN viewer_users v ON v.id = a.viewer_id
LEFT JOIN admin_users d ON d.id = a.decided_by
WHERE a.id = $1;

-- name: DecideSanctionAppeal :execrows
UPDATE sanction_appeals
SET status = sqlc.arg(status), decided_by = sqlc.arg(decided_by), decided_at = now(), note = sqlc.arg(note)
WHERE id = sqlc.arg(id) AND status = 'open';

-- Карточка зрителя для модерации: без почты и приглашений.
-- name: GetViewerModerationCard :one
SELECT id, COALESCE(nickname, '') AS nickname, (email_confirmed_at IS NOT NULL)::boolean AS email_confirmed,
       disabled, created_at
FROM viewer_users WHERE id = $1;

-- name: GetAdminUserForStaff :one
SELECT id, username, role, disabled FROM admin_users WHERE id = $1;

-- name: SetAdminDisabledByID :execrows
UPDATE admin_users SET disabled = $2 WHERE id = $1 AND role = 'moderator';

-- name: RevokeAdminSessionsByID :execrows
UPDATE admin_sessions SET revoked_at = now() WHERE user_id = $1 AND revoked_at IS NULL;
