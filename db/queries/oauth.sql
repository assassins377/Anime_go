-- Вход через Google, Яндекс ID и VK ID (ADR 0090).

-- name: DeleteExpiredOAuthStates :exec
DELETE FROM oauth_states WHERE expires_at < now();

-- name: CreateOAuthState :exec
INSERT INTO oauth_states (state_hash, binding_hash, provider, purpose, user_id, session_hash, code_verifier, nonce, next, invite_hash, expires_at)
VALUES (sqlc.arg(state_hash), sqlc.arg(binding_hash), sqlc.arg(provider), sqlc.arg(purpose), sqlc.narg(user_id), sqlc.narg(session_hash),
        sqlc.arg(code_verifier), sqlc.arg(nonce), sqlc.arg(next), sqlc.narg(invite_hash), sqlc.arg(expires_at));

-- Одноразово: строка удаляется при чтении (повтор того же state — нет строк).
-- name: ConsumeOAuthState :one
DELETE FROM oauth_states WHERE state_hash = $1
RETURNING binding_hash, provider, purpose, user_id, session_hash, code_verifier, nonce, next, invite_hash, expires_at;

-- name: GetOAuthIdentity :one
SELECT i.id, i.user_id, u.disabled, (u.email_confirmed_at IS NOT NULL)::boolean AS email_confirmed
FROM viewer_oauth_identities i JOIN viewer_users u ON u.id = i.user_id
WHERE i.provider = $1 AND i.subject = $2;

-- name: TouchOAuthIdentity :exec
UPDATE viewer_oauth_identities SET last_login_at = now() WHERE id = $1;

-- name: CreateOAuthIdentity :one
INSERT INTO viewer_oauth_identities (user_id, provider, subject, email)
VALUES (sqlc.arg(user_id), sqlc.arg(provider), sqlc.arg(subject), sqlc.narg(email))
RETURNING id;

-- name: ListOAuthIdentities :many
SELECT provider, coalesce(email, '')::text AS email, created_at, last_login_at
FROM viewer_oauth_identities WHERE user_id = $1 ORDER BY provider;

-- name: CountOAuthIdentities :one
SELECT count(*)::int FROM viewer_oauth_identities WHERE user_id = $1;

-- name: DeleteOAuthIdentity :execrows
DELETE FROM viewer_oauth_identities WHERE user_id = $1 AND provider = $2;

-- Повторная открытая регистрация неподтверждённого адреса: привязки прежнего владельца снимаются.
-- name: DeleteOAuthIdentitiesOfUser :execrows
DELETE FROM viewer_oauth_identities WHERE user_id = $1;

-- name: DeleteExpiredOAuthPending :exec
DELETE FROM oauth_pending_signups WHERE expires_at < now();

-- name: CreateOAuthPending :exec
INSERT INTO oauth_pending_signups (token_hash, provider, subject, email, email_verified, invite_hash, next, expires_at)
VALUES (sqlc.arg(token_hash), sqlc.arg(provider), sqlc.arg(subject), sqlc.arg(email), sqlc.arg(email_verified), sqlc.narg(invite_hash), sqlc.arg(next), sqlc.arg(expires_at));

-- name: GetOAuthPending :one
SELECT provider, subject, email, email_verified, invite_hash, next, expires_at
FROM oauth_pending_signups WHERE token_hash = $1;

-- name: ConsumeOAuthPending :one
DELETE FROM oauth_pending_signups WHERE token_hash = $1
RETURNING provider, subject, email, email_verified, invite_hash, next, expires_at;

-- name: CreateViewerUserOAuth :one
INSERT INTO viewer_users (email, password_hash, password_set, email_confirmed_at)
VALUES (sqlc.arg(email), sqlc.arg(password_hash), false, sqlc.narg(email_confirmed_at))
RETURNING id;

-- name: GetViewerAuthInfo :one
SELECT u.password_set, s.created_at AS session_created_at
FROM viewer_sessions s JOIN viewer_users u ON u.id = s.user_id
WHERE s.token_hash = $1 AND s.revoked_at IS NULL;
