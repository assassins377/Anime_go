-- Роли и обязательный ключ доступа (ADR 0027). Рантайм (goanime_app), кроме помеченных «CLI».

-- Действующий код регистрации первого ключа (только по sha256 кода).
-- name: GetAdminEnrollment :one
SELECT e.id, e.user_id, u.username, e.expires_at
FROM admin_passkey_enrollments e JOIN admin_users u ON u.id = e.user_id
WHERE e.code_hash = $1 AND e.used_at IS NULL AND e.revoked_at IS NULL AND e.expires_at > now() AND NOT u.disabled;

-- Одноразовое потребление: параллельная или повторная попытка получает 0 строк.
-- name: UseAdminEnrollment :one
UPDATE admin_passkey_enrollments SET used_at = now()
WHERE code_hash = $1 AND used_at IS NULL AND revoked_at IS NULL AND expires_at > now()
RETURNING id, user_id;

-- Модератора создаёт только функция владельца схемы (роль жёстко 'moderator', автор — действующий admin).
-- name: CreateModerator :one
SELECT f.id::bigint AS id FROM admin_create_moderator(sqlc.arg(actor_id)::bigint, sqlc.arg(username)::text, sqlc.arg(password_hash)::text) AS f(id)
WHERE f.id IS NOT NULL;

-- name: ListStaff :many
SELECT u.id, u.username, u.role, u.disabled, u.created_at, (u.totp_secret IS NOT NULL)::boolean AS totp,
       (SELECT count(*) FROM admin_webauthn_credentials c WHERE c.user_id = u.id)::int AS passkeys
FROM admin_users u ORDER BY u.role, u.username LIMIT 200;

-- CLI: новый код регистрации; прежние неиспользованные коды учётки отзываются отдельно (RevokeAdminEnrollments).
-- name: InsertAdminEnrollment :one
INSERT INTO admin_passkey_enrollments (user_id, code_hash, expires_at)
VALUES (sqlc.arg(user_id), sqlc.arg(code_hash), now() + make_interval(secs => sqlc.arg(ttl_secs)::float8))
RETURNING id, expires_at;

-- name: RevokeAdminEnrollments :execrows
UPDATE admin_passkey_enrollments SET revoked_at = now()
WHERE user_id = $1 AND used_at IS NULL AND revoked_at IS NULL;

-- CLI: утеря всех ключей — удалить ключи и вызовы учётки.
-- name: DeleteAdminPasskeysByUser :execrows
DELETE FROM admin_webauthn_credentials WHERE user_id = $1;

-- name: DeleteWebAuthnChallengesByUser :execrows
DELETE FROM admin_webauthn_challenges WHERE user_id = $1;

-- CLI: роль и состояние учётки.
-- name: GetAdminUserRole :one
SELECT id, role, disabled, (totp_secret IS NOT NULL)::boolean AS totp FROM admin_users WHERE username = $1;

-- name: SetStaffRole :one
SELECT admin_set_staff_role(sqlc.arg(actor_id), sqlc.arg(id), sqlc.arg(role));
