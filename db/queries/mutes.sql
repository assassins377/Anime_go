-- Пользовательский mute (ADR 0094, флаг user_mute). Все запросы ограничены user_id из сессии зрителя.

-- Блокировка строки зрителя на время проверки лимита и вставки (защита от гонки при лимите).
-- name: LockViewerForMute :one
SELECT id FROM viewer_users WHERE id = $1 FOR NO KEY UPDATE;

-- name: ViewerMuteExists :one
SELECT EXISTS (SELECT 1 FROM viewer_mutes WHERE user_id = $1 AND muted_user_id = $2)::bool AS ok;

-- name: CountViewerMutes :one
SELECT count(*) FROM viewer_mutes WHERE user_id = $1;

-- name: InsertViewerMute :exec
INSERT INTO viewer_mutes (user_id, muted_user_id) VALUES ($1, $2)
ON CONFLICT (user_id, muted_user_id) DO NOTHING;

-- name: DeleteViewerMute :execrows
DELETE FROM viewer_mutes WHERE user_id = $1 AND muted_user_id = $2;

-- Целевой зритель существует и не заблокирован (заблокированных и так не видно в комментариях).
-- name: MuteTargetExists :one
SELECT EXISTS (SELECT 1 FROM viewer_users WHERE id = $1 AND NOT disabled)::bool AS ok;

-- Автор видимого комментария серии (та же видимость, что у ListEpisodeComments).
-- name: EpisodeCommentMuteAuthor :one
SELECT coalesce(c.viewer_id, 0)::bigint AS viewer_id
FROM episode_comments c
JOIN episodes e ON e.id = c.episode_id
JOIN anime a ON a.id = e.anime_id
WHERE c.id = sqlc.arg(comment_id) AND a.slug = sqlc.arg(slug) AND e.number = sqlc.arg(number)
  AND c.hidden_at IS NULL AND c.deleted_at IS NULL;

-- Автор видимого комментария опубликованной статьи.
-- name: ArticleCommentMuteAuthor :one
SELECT coalesce(c.viewer_id, 0)::bigint AS viewer_id
FROM article_comments c
JOIN articles a ON a.id = c.article_id
WHERE c.id = sqlc.arg(comment_id) AND a.slug = sqlc.arg(slug)
  AND a.status = 'published' AND a.published_at <= now()
  AND c.hidden_at IS NULL AND c.deleted_at IS NULL;

-- Зритель публичного профиля по коду (как GetPublicProfile).
-- name: PublicProfileMuteTarget :one
SELECT id FROM viewer_users
WHERE public_id = $1::text AND profile_public AND NOT disabled;

-- Кого скрыл зритель (для разметки комментариев и профиля).
-- name: ListMutedIDs :many
SELECT muted_user_id FROM viewer_mutes WHERE user_id = $1;

-- Список «Скрытые пользователи»: только публичные поля (ник, код открытого профиля, одобренный аватар).
-- name: ListViewerMutes :many
SELECT m.muted_user_id, m.created_at,
       coalesce(v.nickname, '')::text AS nickname,
       (CASE WHEN v.profile_public AND NOT v.disabled THEN coalesce(v.public_id, '') ELSE '' END)::text AS public_id,
       (CASE WHEN v.profile_public AND NOT v.disabled THEN coalesce(v.avatar_key, '') ELSE '' END)::text AS avatar_key
FROM viewer_mutes m
JOIN viewer_users v ON v.id = m.muted_user_id
WHERE m.user_id = $1
ORDER BY m.created_at DESC, m.muted_user_id DESC
LIMIT sqlc.arg(lim)::int OFFSET sqlc.arg(off)::int;
