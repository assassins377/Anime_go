-- Аккаунты зрителей (ADR 0014). Запросы рантайма (goanime_app): SELECT/INSERT и UPDATE разрешённых колонок;
-- запросы CLI (bin/admin, goanime_migrator) помечены «CLI». Счётчики попыток — общая login_throttle (auth.sql).

-- name: CreateViewerInvite :one
INSERT INTO viewer_invites (email, token_hash, created_by, expires_at)
VALUES ($1, $2, $3, $4)
RETURNING id;

-- Отзыв прежних неиспользованных приглашений адреса при выдаче нового (действует только последнее).
-- name: RevokeOpenViewerInvites :execrows
UPDATE viewer_invites SET revoked_at = now()
WHERE email = $1 AND used_at IS NULL AND revoked_at IS NULL;

-- name: RevokeViewerInvite :one
UPDATE viewer_invites SET revoked_at = now()
WHERE id = $1 AND used_at IS NULL AND revoked_at IS NULL
RETURNING email;

-- Действующее приглашение по токену (срок проверяет код по времени сервиса).
-- name: GetViewerInvite :one
SELECT id, email, expires_at FROM viewer_invites
WHERE token_hash = $1 AND used_at IS NULL AND revoked_at IS NULL;

-- Погашение приглашения: один оператор, повтор и гонка дают 0 строк.
-- name: UseViewerInvite :execrows
UPDATE viewer_invites SET used_at = now(), user_id = sqlc.arg(user_id)
WHERE id = sqlc.arg(id) AND used_at IS NULL AND revoked_at IS NULL AND expires_at > now();

-- name: ListViewerInvites :many
SELECT i.id, i.email, i.created_at, i.expires_at, i.used_at, i.revoked_at, coalesce(a.username, '')::text AS created_by
FROM viewer_invites i LEFT JOIN admin_users a ON a.id = i.created_by
ORDER BY i.id DESC
LIMIT 200;

-- name: CreateViewerUser :one
INSERT INTO viewer_users (email, password_hash, email_confirmed_at)
VALUES ($1, $2, sqlc.narg(email_confirmed_at))
RETURNING id;

-- name: GetViewerByEmail :one
SELECT id, email, password_hash, disabled, (email_confirmed_at IS NOT NULL)::boolean AS email_confirmed, password_set
FROM viewer_users WHERE email = $1;

-- name: GetViewerByID :one
SELECT id, email, password_hash, disabled, (email_confirmed_at IS NOT NULL)::boolean AS email_confirmed, password_set
FROM viewer_users WHERE id = $1;

-- Никнейм (L3): NULL — убрать. Уникальность без учёта регистра — индекс viewer_users_nickname_key.
-- name: SetViewerNickname :execrows
UPDATE viewer_users SET nickname = sqlc.narg(nickname) WHERE id = sqlc.arg(id) AND NOT disabled;

-- Настройки истории и блока на главной (ADR 0030). Владелец — id из сессии.
-- name: UpdateViewerWatchPrefs :execrows
UPDATE viewer_users
   SET remember_progress = sqlc.arg(remember_progress),
       show_continue_watching = sqlc.arg(show_continue_watching)
 WHERE id = sqlc.arg(id) AND NOT disabled;

-- name: SetViewerPassword :execrows
UPDATE viewer_users SET password_hash = $2, password_changed_at = now(), password_set = true WHERE id = $1;

-- name: SetViewerDisabled :execrows
UPDATE viewer_users SET disabled = $2 WHERE id = $1 AND disabled <> $2;

-- name: ListViewers :many
SELECT u.id, u.email, coalesce(u.nickname, '')::text AS nickname, u.disabled,
       (u.email_confirmed_at IS NOT NULL)::boolean AS email_confirmed, u.created_at,
       (SELECT count(*) FROM viewer_sessions s WHERE s.user_id = u.id AND s.revoked_at IS NULL AND s.expires_at > now())::int AS active_sessions
FROM viewer_users u ORDER BY u.id DESC
LIMIT 200;

-- name: CreateViewerSession :exec
INSERT INTO viewer_sessions (token_hash, user_id, expires_at, device) VALUES ($1, $2, $3, $4);

-- Действующая сессия: не отозвана, учётка не заблокирована (сроки проверяет код).
-- name: GetViewerSession :one
SELECT s.id, s.user_id, u.email, coalesce(u.nickname, '')::text AS nickname,
       (u.email_confirmed_at IS NOT NULL)::boolean AS email_confirmed,
       u.remember_progress, u.show_continue_watching,
       s.created_at, s.last_seen_at, s.expires_at
FROM viewer_sessions s JOIN viewer_users u ON u.id = s.user_id
WHERE s.token_hash = $1 AND s.revoked_at IS NULL AND NOT u.disabled;

-- name: TouchViewerSession :exec
UPDATE viewer_sessions SET last_seen_at = now() WHERE token_hash = $1 AND revoked_at IS NULL;

-- name: RevokeViewerSession :exec
UPDATE viewer_sessions SET revoked_at = now() WHERE token_hash = $1 AND revoked_at IS NULL;

-- Свои действующие сессии (L3): владелец задаётся только сессией, а не формой.
-- name: ListViewerSessions :many
SELECT id, device, created_at, last_seen_at, expires_at FROM viewer_sessions
WHERE user_id = sqlc.arg(user_id) AND revoked_at IS NULL AND expires_at > now() AND last_seen_at > sqlc.arg(idle_after)
ORDER BY last_seen_at DESC, id DESC
LIMIT 50;

-- Завершить одну свою сессию: чужой номер даёт 0 строк (как несуществующий).
-- name: RevokeOwnViewerSession :execrows
UPDATE viewer_sessions SET revoked_at = now()
WHERE id = sqlc.arg(id) AND user_id = sqlc.arg(user_id) AND revoked_at IS NULL;

-- Завершить все свои сессии, кроме текущей.
-- name: RevokeOtherViewerSessions :execrows
UPDATE viewer_sessions SET revoked_at = now()
WHERE user_id = sqlc.arg(user_id) AND token_hash <> sqlc.arg(keep) AND revoked_at IS NULL;

-- Отзыв всех сессий зрителя (смена/сброс пароля, блокировка, решение администратора).
-- name: RevokeViewerSessions :execrows
UPDATE viewer_sessions SET revoked_at = now() WHERE user_id = $1 AND revoked_at IS NULL;

-- name: CreateViewerReset :exec
INSERT INTO viewer_password_resets (token_hash, user_id, expires_at) VALUES ($1, $2, $3);

-- Прежние неиспользованные ссылки сброса гасятся при выдаче новой и после успешного сброса.
-- name: ExpireViewerResets :exec
UPDATE viewer_password_resets SET used_at = now() WHERE user_id = $1 AND used_at IS NULL;

-- Погашение ссылки сброса: один оператор, повтор и гонка дают ошибку «нет строк».
-- name: UseViewerReset :one
UPDATE viewer_password_resets SET used_at = now()
WHERE token_hash = $1 AND used_at IS NULL AND expires_at > now()
RETURNING user_id;

-- name: CheckViewerReset :one
SELECT r.user_id FROM viewer_password_resets r JOIN viewer_users u ON u.id = r.user_id
WHERE r.token_hash = $1 AND r.used_at IS NULL AND r.expires_at > now() AND NOT u.disabled;


-- Подтверждение email (L3, ADR 0018).
-- name: CreateViewerEmailConfirm :exec
INSERT INTO viewer_email_confirmations (token_hash, user_id, expires_at) VALUES ($1, $2, $3);

-- Прежние неиспользованные ссылки гасятся при выдаче новой и после успешного подтверждения.
-- name: ExpireViewerEmailConfirms :exec
UPDATE viewer_email_confirmations SET used_at = now() WHERE user_id = $1 AND used_at IS NULL;

-- Погашение ссылки: один оператор, повтор и гонка дают «нет строк».
-- name: UseViewerEmailConfirm :one
UPDATE viewer_email_confirmations SET used_at = now()
WHERE token_hash = $1 AND used_at IS NULL AND expires_at > now()
RETURNING user_id;

-- name: CheckViewerEmailConfirm :one
SELECT r.user_id FROM viewer_email_confirmations r JOIN viewer_users u ON u.id = r.user_id
WHERE r.token_hash = $1 AND r.used_at IS NULL AND r.expires_at > now() AND NOT u.disabled;

-- Идемпотентно: повторное подтверждение уже подтверждённого — 0 строк, не ошибка.
-- name: ConfirmViewerEmail :execrows
UPDATE viewer_users SET email_confirmed_at = now()
WHERE id = $1 AND email_confirmed_at IS NULL AND NOT disabled;

-- Смена пароля неподтверждённого при повторной открытой регистрации.
-- name: SetViewerPasswordIfUnconfirmed :execrows
UPDATE viewer_users SET password_hash = $2, password_changed_at = now(), password_set = true
WHERE id = $1 AND email_confirmed_at IS NULL AND NOT disabled;

-- CLI: уборка истёкших сессий, ссылок сброса и приглашений.
-- name: DeleteStaleViewerSessions :execrows
DELETE FROM viewer_sessions WHERE expires_at < now() - interval '1 day' OR revoked_at < now() - interval '1 day';

-- name: DeleteStaleViewerResets :execrows
DELETE FROM viewer_password_resets WHERE expires_at < now() - interval '1 day';

-- name: DeleteStaleViewerEmailConfirms :execrows
DELETE FROM viewer_email_confirmations WHERE expires_at < now() - interval '1 day';

-- Предпочитаемый язык писем (ADR 0042).
-- name: GetViewerLocaleByID :one
SELECT locale FROM viewer_users WHERE id = $1;

-- name: GetViewerLocaleByEmail :one
SELECT locale FROM viewer_users WHERE email = $1;

-- name: SetViewerLocaleByID :execrows
UPDATE viewer_users SET locale = sqlc.arg(locale) WHERE id = sqlc.arg(id) AND locale <> sqlc.arg(locale);

-- name: SetViewerLocaleByEmail :execrows
UPDATE viewer_users SET locale = sqlc.arg(locale) WHERE email = sqlc.arg(email) AND locale <> sqlc.arg(locale);

-- Публичный профиль (ADR 0054): только безопасные поля; скрытый, чужой формат и заблокированный — 0 строк (одинаковый 404).
-- name: GetPublicProfile :one
SELECT coalesce(public_id, '')::text AS public_id, coalesce(nickname, '')::text AS nickname, coalesce(bio, '')::text AS bio,
       coalesce(avatar_key, '')::text AS avatar_key, created_at, favorites_public, watchlist_public
FROM viewer_users
WHERE public_id = $1::text AND profile_public AND NOT disabled;

-- name: GetViewerProfileBySession :one
SELECT u.id, coalesce(u.public_id, '')::text AS public_id, u.profile_public, u.favorites_public, u.watchlist_public,
       coalesce(u.nickname, '')::text AS nickname, coalesce(u.bio, '')::text AS bio,
       coalesce(u.avatar_key, '')::text AS avatar_key
FROM viewer_sessions s
JOIN viewer_users u ON u.id = s.user_id
WHERE s.token_hash = $1 AND s.revoked_at IS NULL AND s.expires_at > now() AND NOT u.disabled;

-- name: SetViewerProfilePublic :exec
UPDATE viewer_users SET profile_public = $2, public_id = CASE
  WHEN $2 AND public_id IS NULL THEN $3::text ELSE public_id
END
WHERE id = $1 AND NOT disabled AND (
  NOT $2 OR public_id IS NOT NULL OR $3::text ~ '^[0-9a-f]{32}$'
);

-- name: SetViewerBio :exec
UPDATE viewer_users SET bio = NULLIF($2::text, '') WHERE id = $1 AND NOT disabled;

-- name: RotateViewerPublicID :execrows
UPDATE viewer_users SET public_id = $2::text
WHERE id = $1 AND NOT disabled AND $2::text ~ '^[0-9a-f]{32}$';

-- name: GetViewerProfileByID :one
SELECT id, coalesce(public_id, '')::text AS public_id, profile_public, favorites_public, watchlist_public,
       coalesce(nickname, '')::text AS nickname, coalesce(bio, '')::text AS bio,
       coalesce(avatar_key, '')::text AS avatar_key, disabled,
       (avatar_pending_key IS NOT NULL)::bool AS avatar_pending,
       coalesce(avatar_reject_reason, '')::text AS avatar_reject_reason
FROM viewer_users WHERE id = $1;

-- name: ClearViewerNicknameAdmin :execrows
UPDATE viewer_users SET nickname = NULL WHERE id = $1;

-- name: ClearViewerBioAdmin :execrows
UPDATE viewer_users SET bio = NULL WHERE id = $1;

-- name: ClearViewerAvatarAdmin :execrows
UPDATE viewer_users SET avatar_key = NULL WHERE id = $1;

-- name: ListProfileModeration :many
SELECT id, coalesce(public_id, '')::text AS public_id, profile_public,
       coalesce(nickname, '')::text AS nickname,
       (bio IS NOT NULL AND bio <> '')::bool AS has_bio,
       (avatar_key IS NOT NULL AND avatar_key <> '')::bool AS has_avatar,
       disabled
FROM viewer_users
ORDER BY id DESC
LIMIT 200;

-- Премодерация аватаров (ADR 0076). avatar_key — одобренный (публичный), avatar_pending_key — на проверке.
-- name: GetViewerAvatarStateForUpdate :one
SELECT coalesce(avatar_key, '')::text AS avatar_key, coalesce(avatar_pending_key, '')::text AS pending_key
FROM viewer_users WHERE id = $1 FOR UPDATE;

-- Без премодерации (флаг выключен) и удаление: сразу меняет одобренный аватар, заявка и отказ сбрасываются.
-- name: SetViewerAvatarApproved :exec
UPDATE viewer_users SET avatar_key = NULLIF($2::text, ''), avatar_pending_key = NULL, avatar_pending_at = NULL,
       avatar_reject_reason = NULL, avatar_rejected_at = NULL
WHERE id = $1 AND NOT disabled;

-- name: SetViewerAvatarPending :exec
UPDATE viewer_users SET avatar_pending_key = $2::text, avatar_pending_at = now(),
       avatar_reject_reason = NULL, avatar_rejected_at = NULL
WHERE id = $1 AND NOT disabled;

-- name: DismissViewerAvatarRejection :exec
UPDATE viewer_users SET avatar_reject_reason = NULL, avatar_rejected_at = NULL
WHERE id = $1 AND NOT disabled;

-- name: ListPendingAvatars :many
SELECT id, coalesce(nickname, '')::text AS nickname, avatar_pending_key::text AS pending_key,
       avatar_pending_at, (avatar_key IS NOT NULL AND avatar_key <> '')::bool AS has_approved
FROM viewer_users
WHERE avatar_pending_key IS NOT NULL AND NOT disabled
ORDER BY avatar_pending_at, id
LIMIT 100;

-- Одобрение: только если заявка всё ещё та же (key) — иначе 0 строк (владелец успел заменить файл).
-- name: ApproveViewerAvatar :execrows
UPDATE viewer_users SET avatar_key = avatar_pending_key, avatar_pending_key = NULL, avatar_pending_at = NULL,
       avatar_reject_reason = NULL, avatar_rejected_at = NULL
WHERE id = $1 AND avatar_pending_key = $2::text AND NOT disabled;

-- name: RejectViewerAvatar :execrows
UPDATE viewer_users SET avatar_pending_key = NULL, avatar_pending_at = NULL,
       avatar_reject_reason = $3::text, avatar_rejected_at = now()
WHERE id = $1 AND avatar_pending_key = $2::text;

-- Ключи заявок для уборки осиротевших файлов pending/ (ADR 0079): все строки, в том числе disabled.
-- name: ListPendingAvatarKeys :many
SELECT avatar_pending_key::text AS key
FROM viewer_users
WHERE avatar_pending_key IS NOT NULL;

-- name: PendingAvatarKeyExists :one
SELECT EXISTS(SELECT 1 FROM viewer_users WHERE avatar_pending_key = sqlc.arg(key)::text);

-- Заявки в очереди персонала (не disabled) старше порога — метрика «очередь зависла», заявки не удаляются.
-- name: CountOldPendingAvatars :one
SELECT count(*)::bigint
FROM viewer_users
WHERE avatar_pending_key IS NOT NULL AND NOT disabled AND avatar_pending_at < sqlc.arg(before);

-- Все ключи файлов аватаров, на которые ссылается учётка (одобренный и заявка) — avatars-gc (ADR 0085).
-- name: ListAvatarFileKeys :many
SELECT avatar_key::text AS key FROM viewer_users WHERE avatar_key IS NOT NULL
UNION
SELECT avatar_pending_key::text FROM viewer_users WHERE avatar_pending_key IS NOT NULL;

-- name: AvatarFileKeyInUse :one
SELECT EXISTS(SELECT 1 FROM viewer_users WHERE avatar_key = sqlc.arg(key)::text OR avatar_pending_key = sqlc.arg(key)::text);
