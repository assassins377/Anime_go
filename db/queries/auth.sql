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
SELECT s.user_id, u.username, s.created_at, s.last_seen_at, s.expires_at, s.mfa_at, s.totp_pending,
       u.totp_secret, u.totp_last_step, u.role, s.auth_method
FROM admin_sessions s JOIN admin_users u ON u.id = s.user_id
WHERE s.token_hash = $1 AND s.revoked_at IS NULL AND NOT u.disabled;

-- name: TouchAdminSession :exec
UPDATE admin_sessions SET last_seen_at = now()
WHERE token_hash = $1 AND revoked_at IS NULL;

-- name: RevokeAdminSession :exec
UPDATE admin_sessions SET revoked_at = now()
WHERE token_hash = $1 AND revoked_at IS NULL;

-- Атомарное резервирование попытки ДО проверки пароля/кода: один оператор под блокировкой строки ключа
-- (ON CONFLICT DO UPDATE), поэтому параллельные запросы не читают одно и то же старое значение.
-- Возвращает номер попытки в текущем окне (истёкшее окно начинается заново с 1); > лимита — отказ.
-- name: ReserveLoginAttempt :one
INSERT INTO login_throttle AS t (key, window_start, failures)
VALUES (sqlc.arg(key), now(), 1)
ON CONFLICT (key) DO UPDATE SET
  failures     = CASE WHEN t.window_start <= now() - make_interval(secs => sqlc.arg(window_secs)::float8) THEN 1 ELSE t.failures + 1 END,
  window_start = CASE WHEN t.window_start <= now() - make_interval(secs => sqlc.arg(window_secs)::float8) THEN now() ELSE t.window_start END
RETURNING failures;

-- Возврат зарезервированной попытки после успеха (успешные входы не расходуют лимит по IP).
-- name: RefundLoginAttempt :exec
UPDATE login_throttle SET failures = greatest(failures - 1, 0) WHERE key = $1;

-- name: ClearLoginFailures :exec
UPDATE login_throttle SET failures = 0 WHERE key = $1;

-- Повышенная сессия (после TOTP или ключа): новый токен, тот же или более короткий абсолютный срок
-- (ротация при повышении привилегий); auth_method — чем подтверждён вход (ADR 0027).
-- name: CreateAdminSessionMFA :exec
INSERT INTO admin_sessions (token_hash, user_id, expires_at, mfa_at, auth_method)
VALUES (sqlc.arg(token_hash), sqlc.arg(user_id), sqlc.arg(expires_at), now(), sqlc.arg(auth_method));

-- name: SetSessionTOTPPending :exec
UPDATE admin_sessions SET totp_pending = $2
WHERE token_hash = $1 AND revoked_at IS NULL AND mfa_at IS NULL;

-- Включение TOTP и запись кодов восстановления одним оператором; 0 строк — TOTP уже включён.
-- name: EnableAdminTOTP :execrows
WITH u AS (
  UPDATE admin_users SET totp_secret = sqlc.arg(secret), totp_last_step = sqlc.arg(step)::bigint, totp_enabled_at = now()
  WHERE id = sqlc.arg(user_id) AND totp_secret IS NULL
  RETURNING id
)
INSERT INTO admin_recovery_codes (user_id, code_hash)
SELECT u.id, h FROM u, unnest(sqlc.arg(code_hashes)::bytea[]) AS h;

-- Защита от повтора: шаг принимается, только если он больше последнего использованного.
-- name: UseTOTPStep :execrows
UPDATE admin_users SET totp_last_step = sqlc.arg(step)::bigint
WHERE id = sqlc.arg(user_id) AND totp_secret IS NOT NULL AND (totp_last_step IS NULL OR totp_last_step < sqlc.arg(step)::bigint);

-- name: UseRecoveryCode :execrows
UPDATE admin_recovery_codes SET used_at = now()
WHERE user_id = $1 AND code_hash = $2 AND used_at IS NULL;

-- CLI: сброс TOTP (коды удаляются, сессии отзываются отдельно).
-- name: ResetAdminTOTP :execrows
UPDATE admin_users SET totp_secret = NULL, totp_last_step = NULL, totp_enabled_at = NULL WHERE username = $1;

-- name: DeleteAdminRecoveryCodes :execrows
DELETE FROM admin_recovery_codes WHERE user_id = (SELECT id FROM admin_users WHERE username = $1);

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
SELECT u.username, u.role, u.disabled, u.created_at, (u.totp_secret IS NOT NULL) AS totp,
       (SELECT count(*) FROM admin_recovery_codes r WHERE r.user_id = u.id AND r.used_at IS NULL)::int AS recovery_left,
       (SELECT count(*) FROM admin_sessions s WHERE s.user_id = u.id AND s.revoked_at IS NULL AND s.expires_at > now())::int AS active_sessions,
       (SELECT count(*) FROM admin_webauthn_credentials c WHERE c.user_id = u.id)::int AS passkeys
FROM admin_users u ORDER BY u.username;

-- CLI: уборка истёкших/отозванных сессий и старых счётчиков.
-- name: DeleteStaleAdminSessions :execrows
DELETE FROM admin_sessions WHERE expires_at < now() - interval '1 day' OR revoked_at < now() - interval '1 day';

-- name: DeleteStaleLoginThrottle :execrows
DELETE FROM login_throttle WHERE window_start < now() - interval '1 day';

-- Рантайм: все сессии учётки отзываются после регистрации первого ключа по коду (ADR 0027).
-- name: RevokeAdminSessionsByUser :execrows
UPDATE admin_sessions SET revoked_at = now() WHERE user_id = $1 AND revoked_at IS NULL;
