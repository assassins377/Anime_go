-- Автоматические сроки хранения (ADR 0085): bin/admin retention-purge под ролью-мигратором.
-- Каждый запрос удаляет не больше lim строк (пакет в своей транзакции); FOR UPDATE SKIP LOCKED —
-- строки, занятые параллельной правкой, ждут следующего запуска. Открытые обращения, жалобы и апелляции не трогаются.

-- Мягко удалённый комментарий к серии: старше срока, без ответов (любых — ответы удаляются раньше родителя,
-- ON DELETE SET NULL не поднимает ответ в корень) и без открытой жалобы.
-- name: RetentionDeleteEpisodeComments :execrows
DELETE FROM episode_comments
WHERE id IN (
  SELECT c.id FROM episode_comments c
  WHERE c.deleted_at IS NOT NULL AND c.deleted_at < now() - make_interval(days => sqlc.arg(days)::int)
    AND NOT EXISTS (SELECT 1 FROM episode_comments ch WHERE ch.parent_id = c.id)
    AND NOT EXISTS (SELECT 1 FROM comment_reports r
                    WHERE r.target_kind = 'episode_comment' AND r.target_id = c.id AND r.status = 'open')
  ORDER BY c.id
  LIMIT sqlc.arg(lim)::int
  FOR UPDATE OF c SKIP LOCKED
);

-- name: RetentionCountEpisodeComments :one
SELECT count(*)::bigint FROM episode_comments c
WHERE c.deleted_at IS NOT NULL AND c.deleted_at < now() - make_interval(days => sqlc.arg(days)::int)
  AND NOT EXISTS (SELECT 1 FROM episode_comments ch WHERE ch.parent_id = c.id)
  AND NOT EXISTS (SELECT 1 FROM comment_reports r
                  WHERE r.target_kind = 'episode_comment' AND r.target_id = c.id AND r.status = 'open');

-- name: RetentionDeleteArticleComments :execrows
DELETE FROM article_comments
WHERE id IN (
  SELECT c.id FROM article_comments c
  WHERE c.deleted_at IS NOT NULL AND c.deleted_at < now() - make_interval(days => sqlc.arg(days)::int)
    AND NOT EXISTS (SELECT 1 FROM article_comments ch WHERE ch.parent_id = c.id)
    AND NOT EXISTS (SELECT 1 FROM comment_reports r
                    WHERE r.target_kind = 'article_comment' AND r.target_id = c.id AND r.status = 'open')
  ORDER BY c.id
  LIMIT sqlc.arg(lim)::int
  FOR UPDATE OF c SKIP LOCKED
);

-- name: RetentionCountArticleComments :one
SELECT count(*)::bigint FROM article_comments c
WHERE c.deleted_at IS NOT NULL AND c.deleted_at < now() - make_interval(days => sqlc.arg(days)::int)
  AND NOT EXISTS (SELECT 1 FROM article_comments ch WHERE ch.parent_id = c.id)
  AND NOT EXISTS (SELECT 1 FROM comment_reports r
                  WHERE r.target_kind = 'article_comment' AND r.target_id = c.id AND r.status = 'open');

-- Разобранная жалоба (resolved/rejected) через срок после разбора. Открытые — никогда.
-- name: RetentionDeleteReports :execrows
DELETE FROM comment_reports
WHERE id IN (
  SELECT r.id FROM comment_reports r
  WHERE r.status <> 'open' AND r.handled_at IS NOT NULL
    AND r.handled_at < now() - make_interval(days => sqlc.arg(days)::int)
  ORDER BY r.id
  LIMIT sqlc.arg(lim)::int
  FOR UPDATE SKIP LOCKED
);

-- name: RetentionCountReports :one
SELECT count(*)::bigint FROM comment_reports r
WHERE r.status <> 'open' AND r.handled_at IS NOT NULL
  AND r.handled_at < now() - make_interval(days => sqlc.arg(days)::int);

-- Закрытое обращение: последняя правка (смена состояния, заметка) и последний ответ старше срока.
-- new/answered не трогаются. Ответы удаляются каскадом (00034).
-- name: RetentionDeleteFeedbackClosed :execrows
DELETE FROM feedback_messages
WHERE id IN (
  SELECT f.id FROM feedback_messages f
  WHERE f.state = 'closed' AND f.updated_at < now() - make_interval(days => sqlc.arg(days)::int)
    AND NOT EXISTS (SELECT 1 FROM feedback_replies fr
                    WHERE fr.feedback_id = f.id AND fr.created_at >= now() - make_interval(days => sqlc.arg(days)::int))
  ORDER BY f.id
  LIMIT sqlc.arg(lim)::int
  FOR UPDATE OF f SKIP LOCKED
);

-- name: RetentionCountFeedbackClosed :one
SELECT count(*)::bigint FROM feedback_messages f
WHERE f.state = 'closed' AND f.updated_at < now() - make_interval(days => sqlc.arg(days)::int)
  AND NOT EXISTS (SELECT 1 FROM feedback_replies fr
                  WHERE fr.feedback_id = f.id AND fr.created_at >= now() - make_interval(days => sqlc.arg(days)::int));

-- Обращение, помеченное спамом, через короткий срок после пометки.
-- name: RetentionDeleteFeedbackSpam :execrows
DELETE FROM feedback_messages
WHERE id IN (
  SELECT f.id FROM feedback_messages f
  WHERE f.state = 'spam' AND f.updated_at < now() - make_interval(days => sqlc.arg(days)::int)
  ORDER BY f.id
  LIMIT sqlc.arg(lim)::int
  FOR UPDATE SKIP LOCKED
);

-- name: RetentionCountFeedbackSpam :one
SELECT count(*)::bigint FROM feedback_messages f
WHERE f.state = 'spam' AND f.updated_at < now() - make_interval(days => sqlc.arg(days)::int);

-- Рассмотренная апелляция — только когда сама санкция закончилась (снята или истекла) раньше срока.
-- Пока санкция действует, апелляция остаётся: UNIQUE (sanction_id) запрещает повторную подачу (ADR 0036).
-- Сами санкции не удаляются.
-- name: RetentionDeleteAppeals :execrows
DELETE FROM sanction_appeals
WHERE id IN (
  SELECT a.id FROM sanction_appeals a
  JOIN viewer_sanctions s ON s.id = a.sanction_id
  WHERE a.status <> 'open' AND a.decided_at IS NOT NULL
    AND a.decided_at < now() - make_interval(days => sqlc.arg(days)::int)
    AND (s.revoked_at < now() - make_interval(days => sqlc.arg(days)::int)
         OR (s.ends_at IS NOT NULL AND s.ends_at < now() - make_interval(days => sqlc.arg(days)::int)))
  ORDER BY a.id
  LIMIT sqlc.arg(lim)::int
  FOR UPDATE OF a SKIP LOCKED
);

-- name: RetentionCountAppeals :one
SELECT count(*)::bigint FROM sanction_appeals a
JOIN viewer_sanctions s ON s.id = a.sanction_id
WHERE a.status <> 'open' AND a.decided_at IS NOT NULL
  AND a.decided_at < now() - make_interval(days => sqlc.arg(days)::int)
  AND (s.revoked_at < now() - make_interval(days => sqlc.arg(days)::int)
       OR (s.ends_at IS NOT NULL AND s.ends_at < now() - make_interval(days => sqlc.arg(days)::int)));

-- Последний запуск очистки — для метрик (рантайм-роль читает журнал, ADR 0024).
-- name: LastRetentionRun :one
SELECT at, details FROM admin_audit_log
WHERE action = 'retention.purge'
ORDER BY at DESC, id DESC
LIMIT 1;

-- Прочитанные уведомления на сайте старше срока (ADR 0092). Непрочитанные не трогаются.
-- name: RetentionDeleteReadNotifications :execrows
DELETE FROM viewer_notifications
WHERE id IN (
  SELECT n.id FROM viewer_notifications n
  WHERE n.read_at IS NOT NULL
    AND n.read_at < now() - make_interval(days => sqlc.arg(days)::int)
  ORDER BY n.id
  LIMIT sqlc.arg(lim)::int
  FOR UPDATE SKIP LOCKED
);

-- name: RetentionCountReadNotifications :one
SELECT count(*)::bigint FROM viewer_notifications n
WHERE n.read_at IS NOT NULL
  AND n.read_at < now() - make_interval(days => sqlc.arg(days)::int);
