-- Ключи доступа администратора (ADR 0023). Рантайм (goanime_app). Владелец — всегда из сессии.

-- name: AdminWebAuthnUser :one
SELECT id, username, webauthn_handle FROM admin_users WHERE id = $1 AND NOT disabled;

-- name: ListAdminPasskeys :many
SELECT id, credential_id, public_key, sign_count, backup_eligible, backup_state, attestation_fmt, transports, aaguid,
       name, created_at, last_used_at
FROM admin_webauthn_credentials WHERE user_id = $1 ORDER BY id LIMIT 20;

-- name: CountAdminPasskeys :one
SELECT count(*)::int FROM admin_webauthn_credentials WHERE user_id = $1;

-- name: InsertAdminPasskey :one
INSERT INTO admin_webauthn_credentials (user_id, credential_id, public_key, sign_count, backup_eligible, backup_state,
  attestation_fmt, transports, aaguid, name)
VALUES (sqlc.arg(user_id), sqlc.arg(credential_id), sqlc.arg(public_key), sqlc.arg(sign_count), sqlc.arg(backup_eligible),
  sqlc.arg(backup_state), sqlc.arg(attestation_fmt), sqlc.arg(transports), sqlc.narg(aaguid), sqlc.arg(name))
RETURNING id;

-- Счётчик меняется, только если с момента чтения его никто не изменил (параллельный вход тем же ключом).
-- name: UseAdminPasskey :execrows
UPDATE admin_webauthn_credentials SET sign_count = sqlc.arg(new_count), backup_state = sqlc.arg(backup_state), last_used_at = now()
WHERE id = sqlc.arg(id) AND user_id = sqlc.arg(user_id) AND sign_count = sqlc.arg(old_count);

-- name: DeleteAdminPasskey :execrows
DELETE FROM admin_webauthn_credentials WHERE id = sqlc.arg(id) AND user_id = sqlc.arg(user_id);

-- name: PutWebAuthnChallenge :exec
INSERT INTO admin_webauthn_challenges (session_hash, purpose, user_id, data, expires_at)
VALUES (sqlc.arg(session_hash), sqlc.arg(purpose), sqlc.narg(user_id), sqlc.arg(data), sqlc.arg(expires_at))
ON CONFLICT (session_hash, purpose) DO UPDATE SET user_id = EXCLUDED.user_id, data = EXCLUDED.data, expires_at = EXCLUDED.expires_at;

-- Одноразовое потребление: вторая попытка с тем же вызовом получает 0 строк.
-- name: TakeWebAuthnChallenge :one
DELETE FROM admin_webauthn_challenges WHERE session_hash = sqlc.arg(session_hash) AND purpose = sqlc.arg(purpose)
RETURNING user_id, data, expires_at;

-- name: PurgeWebAuthnChallenges :exec
DELETE FROM admin_webauthn_challenges WHERE expires_at < sqlc.arg(before);

-- Поиск учётки по userHandle для usernameless входа (ADR 0062). disabled проверяет приложение
-- тем же ответом, что и неизвестный handle (без перечисления учеток).
-- name: AdminWebAuthnUserByHandle :one
SELECT id, username, webauthn_handle, disabled FROM admin_users WHERE webauthn_handle = $1;
