-- Подтверждение действия ключом доступа (ADR 0064). Рантайм (goanime_app).

-- name: PutWebAuthnActionChallenge :exec
INSERT INTO admin_webauthn_action_challenges (session_hash, purpose, user_id, target_type, target_id, params_hash, data, expires_at)
VALUES (sqlc.arg(session_hash), sqlc.arg(purpose), sqlc.arg(user_id), sqlc.arg(target_type), sqlc.arg(target_id),
        sqlc.arg(params_hash), sqlc.arg(data), sqlc.arg(expires_at))
ON CONFLICT (session_hash) DO UPDATE SET
  purpose = EXCLUDED.purpose, user_id = EXCLUDED.user_id, target_type = EXCLUDED.target_type,
  target_id = EXCLUDED.target_id, params_hash = EXCLUDED.params_hash, data = EXCLUDED.data, expires_at = EXCLUDED.expires_at;

-- Одноразовое потребление только при полном совпадении привязки; иначе 0 строк (чужое действие не забирает вызов).
-- name: TakeWebAuthnActionChallenge :one
DELETE FROM admin_webauthn_action_challenges
WHERE session_hash = sqlc.arg(session_hash) AND purpose = sqlc.arg(purpose) AND user_id = sqlc.arg(user_id)
  AND target_type = sqlc.arg(target_type) AND target_id = sqlc.arg(target_id) AND params_hash = sqlc.arg(params_hash)
RETURNING data, expires_at;

-- name: PurgeWebAuthnActionChallenges :exec
DELETE FROM admin_webauthn_action_challenges WHERE expires_at < sqlc.arg(before);
