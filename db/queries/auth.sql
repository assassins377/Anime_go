-- Вход администратора (ADR 0005). Запросы рантайма (goanime_app): только SELECT/INSERT
-- и UPDATE разрешённых колонок; запросы CLI (bin/admin, goanime_migrator) помечены «CLI».

-- name: GetAdminUserByUsername :one
SELECT id, username, password_hash, disabled
FROM admin_users
WHERE username = $1;

-- name: CreateAdminSession :exec
INSERT INTO admin_sessions (token_hash, user_id, expires_at)
VALUES ($1, $2, $3);

-- Действующая сессия: не отозвана, пользователь не заблокирован (сроки проверяет код).
-- name: GetAdminSession :one
SELECT s.user_id, u.username, s.created_at, s.last_seen_at, s.expires_at
FROM admin_sessions s JOIN admin_users u ON u.id = s.user_id
WHERE s.token_hash = $1 AND s.revoked_at IS NULL AND NOT u.disabled;

-- name: TouchAdminSession :exec
UPDATE admin_sessions SET last_seen_at = now()
WHERE token_hash = $1 AND revoked_at IS NULL;

-- name: RevokeAdminSession :exec
UPDATE admin_sessions SET revoked_at = now()
WHERE token_hash = $1 AND revoked_at IS NULL;

-- Неудачи по ключу в текущем окне (0 — окно истекло или записи нет).
-- name: LoginFailures :one
SELECT COALESCE((SELECT failures FROM login_throttle
                 WHERE key = sqlc.arg(key) AND window_start > now() - make_interval(secs => sqlc.arg(window_secs)::float8)), 0)::int AS failures;

-- name: RecordLoginFailure :exec
INSERT INTO login_throttle AS t (key, window_start, failures)
VALUES (sqlc.arg(key), now(), 1)
ON CONFLICT (key) DO UPDATE SET
  failures     = CASE WHEN t.window_start <= now() - make_interval(secs => sqlc.arg(window_secs)::float8) THEN 1 ELSE t.failures + 1 END,
  window_start = CASE WHEN t.window_start <= now() - make_interval(secs => sqlc.arg(window_secs)::float8) THEN now() ELSE t.window_start END;

-- name: ClearLoginFailures :exec
UPDATE login_throttle SET failures = 0 WHERE key = $1;

-- CLI: создание учётной записи.
-- name: CreateAdminUser :one
INSERT INTO admin_users (username, password_hash) VALUES ($1, $2) RETURNING id;

-- CLI: смена пароля.
-- name: SetAdminPassword :execrows
UPDATE admin_users SET password_hash = $2, password_changed_at = now() WHERE username = $1;

-- CLI: блокировка/разблокировка.
-- name: SetAdminDisabled :execrows
UPDATE admin_users SET disabled = $2 WHERE username = $1;

-- CLI: удаление (сессии — каскадом).
-- name: DeleteAdminUser :execrows
DELETE FROM admin_users WHERE username = $1;

-- CLI: отзыв всех сессий пользователя.
-- name: RevokeAdminUserSessions :execrows
UPDATE admin_sessions SET revoked_at = now()
WHERE revoked_at IS NULL AND user_id = (SELECT id FROM admin_users WHERE username = $1);

-- CLI: список учётных записей.
-- name: ListAdminUsers :many
SELECT u.username, u.disabled, u.created_at,
       (SELECT count(*) FROM admin_sessions s WHERE s.user_id = u.id AND s.revoked_at IS NULL AND s.expires_at > now())::int AS active_sessions
FROM admin_users u ORDER BY u.username;

-- CLI: уборка истёкших/отозванных сессий и старых счётчиков.
-- name: DeleteStaleAdminSessions :execrows
DELETE FROM admin_sessions WHERE expires_at < now() - interval '1 day' OR revoked_at < now() - interval '1 day';

-- name: DeleteStaleLoginThrottle :execrows
DELETE FROM login_throttle WHERE window_start < now() - interval '1 day';
