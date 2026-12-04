-- Неактивные аккаунты зрителей (ADR 0086). Постановку и удаление делает bin/admin retention-purge
-- (роль-мигратор), отправку писем — воркер в goanime (рантайм-роль, только SELECT/UPDATE очереди).
-- Не затрагиваются: заблокированные (disabled) и с действующей санкцией на вход — войти они не могут,
-- судьбу таких учёток решает персонал; персонал (admin_users) — другая таблица.

-- Поставить предупреждение: неактивен дольше (срок − срок предупреждения), предупреждения в этом цикле
-- ещё не было. Не больше lim за запуск — это и есть ограничение частоты писем за ночь.
-- name: RetentionEnqueueInactiveWarnings :execrows
INSERT INTO inactive_account_warnings (viewer_id, active_at, warning_days)
SELECT u.id, u.last_active_at, sqlc.arg(warning_days)::int
FROM viewer_users u
WHERE u.last_active_at < now() - make_interval(days => sqlc.arg(warn_after_days)::int)
  AND u.inactive_warned_at IS NULL
  AND NOT u.disabled
  AND NOT EXISTS (SELECT 1 FROM viewer_sanctions s
                  WHERE s.viewer_id = u.id AND s.kind = 'login' AND s.revoked_at IS NULL
                    AND s.starts_at <= now() AND (s.ends_at IS NULL OR s.ends_at > now()))
  AND NOT EXISTS (SELECT 1 FROM inactive_account_warnings w
                  WHERE w.viewer_id = u.id AND w.active_at = u.last_active_at)
ORDER BY u.last_active_at, u.id
LIMIT sqlc.arg(lim)::int
ON CONFLICT (viewer_id, active_at) DO NOTHING;

-- name: RetentionCountInactiveWarnings :one
SELECT count(*)::bigint
FROM viewer_users u
WHERE u.last_active_at < now() - make_interval(days => sqlc.arg(warn_after_days)::int)
  AND u.inactive_warned_at IS NULL
  AND NOT u.disabled
  AND NOT EXISTS (SELECT 1 FROM viewer_sanctions s
                  WHERE s.viewer_id = u.id AND s.kind = 'login' AND s.revoked_at IS NULL
                    AND s.starts_at <= now() AND (s.ends_at IS NULL OR s.ends_at > now()))
  AND NOT EXISTS (SELECT 1 FROM inactive_account_warnings w
                  WHERE w.viewer_id = u.id AND w.active_at = u.last_active_at);

-- Удалить: неактивен дольше срока, предупреждение этого цикла действительно отправлено (warned_at
-- позже last_active_at; любой вход его сбрасывает) не позже чем срок предупреждения назад.
-- Удаление — общей функцией delete_viewer_accounts (миграция 00046, ADR 0087): тот же каскад, что при
-- самостоятельном удалении и удалении по запросу. Личные данные удаляются; комментарии, обращения и
-- жалобы остаются без привязки (ON DELETE SET NULL), приглашение с адресом удаляется.
-- name: RetentionDeleteInactiveViewers :one
SELECT delete_viewer_accounts(ARRAY(
  SELECT u.id FROM viewer_users u
  WHERE u.last_active_at < now() - make_interval(days => sqlc.arg(days)::int)
    AND u.inactive_warned_at IS NOT NULL
    AND u.inactive_warned_at > u.last_active_at
    AND u.inactive_warned_at < now() - make_interval(days => sqlc.arg(warning_days)::int)
    AND NOT u.disabled
    AND NOT EXISTS (SELECT 1 FROM viewer_sanctions s
                    WHERE s.viewer_id = u.id AND s.kind = 'login' AND s.revoked_at IS NULL
                      AND s.starts_at <= now() AND (s.ends_at IS NULL OR s.ends_at > now()))
  ORDER BY u.id
  LIMIT sqlc.arg(lim)::int
  FOR UPDATE SKIP LOCKED
))::bigint AS deleted;

-- name: RetentionCountInactiveViewers :one
SELECT count(*)::bigint FROM viewer_users u
WHERE u.last_active_at < now() - make_interval(days => sqlc.arg(days)::int)
  AND u.inactive_warned_at IS NOT NULL
  AND u.inactive_warned_at > u.last_active_at
  AND u.inactive_warned_at < now() - make_interval(days => sqlc.arg(warning_days)::int)
  AND NOT u.disabled
  AND NOT EXISTS (SELECT 1 FROM viewer_sanctions s
                  WHERE s.viewer_id = u.id AND s.kind = 'login' AND s.revoked_at IS NULL
                    AND s.starts_at <= now() AND (s.ends_at IS NULL OR s.ends_at > now()));

-- Письма, которые не удалось отправить после всех попыток (учётка из-за этого не удаляется).
-- name: CountFailedInactiveWarnings :one
SELECT count(*)::bigint FROM inactive_account_warnings WHERE state = 'failed';

-- Воркер: взять одно задание (зависшее в sending дольше 5 минут — повторно).
-- name: ClaimInactiveWarning :one
WITH next AS (
  SELECT id FROM inactive_account_warnings
  WHERE (state = 'queued' AND run_after <= now())
     OR (state = 'sending' AND updated_at < now() - interval '5 minutes')
  ORDER BY run_after, id
  LIMIT 1
  FOR UPDATE SKIP LOCKED
)
UPDATE inactive_account_warnings w
SET state = 'sending', attempts = w.attempts + 1, updated_at = now()
FROM next
WHERE w.id = next.id
RETURNING w.id, w.viewer_id, w.active_at, w.warning_days, w.attempts;

-- name: GetInactiveWarningMail :one
SELECT u.email, u.locale, u.disabled, u.last_active_at, u.inactive_warned_at
FROM viewer_users u WHERE u.id = $1;

-- Отправлено: отметка у учётки — только если цикл тот же (вход после постановки письмо отменил бы).
-- name: MarkInactiveWarned :execrows
UPDATE viewer_users SET inactive_warned_at = now()
WHERE id = sqlc.arg(viewer_id) AND last_active_at = sqlc.arg(active_at) AND inactive_warned_at IS NULL;

-- name: FinishInactiveWarningSent :exec
UPDATE inactive_account_warnings SET state = 'sent', sent_at = now(), last_error = NULL, updated_at = now()
WHERE id = $1;

-- name: FinishInactiveWarning :exec
UPDATE inactive_account_warnings SET state = sqlc.arg(state), last_error = sqlc.narg(last_error), updated_at = now()
WHERE id = sqlc.arg(id);

-- name: RetryInactiveWarning :exec
UPDATE inactive_account_warnings SET state = 'queued', run_after = sqlc.arg(run_after), last_error = sqlc.narg(last_error), updated_at = now()
WHERE id = sqlc.arg(id);
