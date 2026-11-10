-- Обратная связь (00020, ADR 0019).

-- name: InsertFeedback :one
INSERT INTO feedback_messages (ref, category, subject, body, reply_email, viewer_id)
VALUES (@ref, @category, @subject, @body, sqlc.narg(reply_email), sqlc.narg(viewer_id))
RETURNING id;

-- name: AdminListFeedback :many
-- Очередь: фильтры из серверного allowlist ('' — все), страница по id (before = 0 — с начала).
SELECT f.id, f.ref, f.category, f.subject, f.state, f.created_at
FROM feedback_messages f
WHERE (@category::text = '' OR f.category = @category::text)
  AND (@state::text = '' OR f.state = @state::text)
  AND (@before::bigint = 0 OR f.id < @before::bigint)
ORDER BY f.id DESC
LIMIT @lim;

-- name: AdminGetFeedback :one
SELECT f.id, f.ref, f.category, f.subject, f.body, f.reply_email, f.state, f.note, f.created_at, f.updated_at,
       u.email AS viewer_email
FROM feedback_messages f
LEFT JOIN viewer_users u ON u.id = f.viewer_id
WHERE f.id = @id;

-- name: AdminSetFeedbackState :execrows
UPDATE feedback_messages SET state = @state, updated_at = now() WHERE id = @id AND state <> @state;

-- name: AdminSetFeedbackNote :execrows
UPDATE feedback_messages SET note = @note, updated_at = now() WHERE id = @id;
