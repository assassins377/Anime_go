-- Обратная связь (00020, ADR 0019; ответы — 00034, ADR 0050).

-- name: InsertFeedback :one
INSERT INTO feedback_messages (ref, category, subject, body, reply_email, viewer_id, locale)
VALUES (@ref, @category, @subject, @body, sqlc.narg(reply_email), sqlc.narg(viewer_id), @locale)
RETURNING id;

-- name: AdminListFeedback :many
-- Очередь: фильтры из серверного allowlist ('' — все); before: старше (id <), after: новее (id >), 0 — без границы.
-- При after сортировка ASC, вызывающий разворачивает.
SELECT f.id, f.ref, f.category, f.subject, f.state, f.created_at
FROM feedback_messages f
WHERE (@category::text = '' OR f.category = @category::text)
  AND (@state::text = '' OR f.state = @state::text)
  AND (@before::bigint = 0 OR f.id < @before::bigint)
  AND (@after::bigint = 0 OR f.id > @after::bigint)
ORDER BY CASE WHEN @after::bigint <> 0 THEN f.id END ASC,
         CASE WHEN @after::bigint = 0 THEN f.id END DESC
LIMIT @lim;

-- name: AdminGetFeedback :one
SELECT f.id, f.ref, f.category, f.subject, f.body, f.reply_email, f.state, f.note, f.locale, f.created_at, f.updated_at,
       u.email AS viewer_email, COALESCE(u.locale, '') AS viewer_locale
FROM feedback_messages f
LEFT JOIN viewer_users u ON u.id = f.viewer_id
WHERE f.id = @id;

-- name: AdminSetFeedbackState :execrows
UPDATE feedback_messages SET state = @state, updated_at = now() WHERE id = @id AND state <> @state;

-- name: AdminSetFeedbackNote :execrows
UPDATE feedback_messages SET note = @note, updated_at = now() WHERE id = @id;

-- name: AdminInsertFeedbackReply :one
INSERT INTO feedback_replies (feedback_id, author_id, body)
VALUES (@feedback_id, @author_id, @body)
RETURNING id, created_at;

-- name: AdminListFeedbackReplies :many
SELECT r.id, r.body, r.created_at, u.username AS author
FROM feedback_replies r
JOIN admin_users u ON u.id = r.author_id
WHERE r.feedback_id = @feedback_id
ORDER BY r.id;
