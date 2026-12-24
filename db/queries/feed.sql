-- Социальная лента активности (L5, ADR 0097, флаг social_feed). Только чтение существующих таблиц, без миграции.
-- Лента общая и постраничная: UNION ALL источников, порядок по времени события (новые сверху).

-- name: ListFeedEpisodes :many
SELECT 'episode'::text AS kind, e.published_at AS at, e.id AS item_id,
       a.slug AS anime_slug, a.title AS anime_title, a.title_en AS anime_title_en,
       e.number::int AS episode_number, e.title AS episode_title, e.title_en AS episode_title_en,
       ''::text AS article_slug, ''::text AS article_title, ''::text AS article_title_en,
       ''::text AS body, ''::text AS nickname, ''::text AS public_id, ''::text AS avatar_key
FROM episodes e
JOIN anime a ON a.id = e.anime_id AND a.status = 'published'
WHERE sqlc.arg(enabled)::bool
  AND e.status = 'published'
  AND EXISTS ( -- права действуют и покрывают страну посетителя или весь мир (ADR 0015, ADR 0022, ADR 0025)
    SELECT 1 FROM content_rights r
    WHERE r.anime_id = e.anime_id AND (r.episode_id IS NULL OR r.episode_id = e.id)
      AND r.state = 'approved' AND r.valid_from <= current_date AND (r.valid_until IS NULL OR r.valid_until >= current_date)
      AND 'stream' = ANY (string_to_array(r.uses, ','))
      AND (r.territories = 'WW'
           OR (sqlc.arg(country)::text ~ '^[A-Z]{2}$' AND sqlc.arg(country)::text NOT IN ('WW', 'XX', 'ZZ', 'EU', 'AP', 'UN', 'QO')
               AND sqlc.arg(country)::text = ANY (string_to_array(r.territories, ',')))))
ORDER BY e.published_at DESC, e.id DESC
LIMIT sqlc.arg(lim)::int;

-- Видимые комментарии серий: как ListEpisodeComments (hidden_at и deleted_at пусты), автор существует и не заблокирован,
-- серия и тайтл опубликованы и доступны в стране посетителя; авторы, скрытые посетителем (user_mute), не показываются.
-- name: ListFeedEpisodeComments :many
SELECT 'episode_comment'::text AS kind, c.created_at AS at, c.id AS item_id,
       a.slug AS anime_slug, a.title AS anime_title, a.title_en AS anime_title_en,
       e.number::int AS episode_number, e.title AS episode_title, e.title_en AS episode_title_en,
       ''::text AS article_slug, ''::text AS article_title, ''::text AS article_title_en,
       c.body,
       coalesce(u.nickname, '')::text AS nickname,
       (CASE WHEN sqlc.arg(profiles)::bool AND u.profile_public THEN coalesce(u.public_id, '') ELSE '' END)::text AS public_id,
       (CASE WHEN sqlc.arg(profiles)::bool AND u.profile_public THEN coalesce(u.avatar_key, '') ELSE '' END)::text AS avatar_key
FROM episode_comments c
JOIN viewer_users u ON u.id = c.viewer_id AND NOT u.disabled
JOIN episodes e ON e.id = c.episode_id AND e.status = 'published'
JOIN anime a ON a.id = e.anime_id AND a.status = 'published'
WHERE sqlc.arg(enabled)::bool
  AND c.hidden_at IS NULL AND c.deleted_at IS NULL
  AND NOT EXISTS (SELECT 1 FROM viewer_mutes m WHERE m.user_id = sqlc.arg(viewer_id)::bigint AND m.muted_user_id = u.id)
  AND EXISTS (
    SELECT 1 FROM content_rights r
    WHERE r.anime_id = e.anime_id AND (r.episode_id IS NULL OR r.episode_id = e.id)
      AND r.state = 'approved' AND r.valid_from <= current_date AND (r.valid_until IS NULL OR r.valid_until >= current_date)
      AND 'stream' = ANY (string_to_array(r.uses, ','))
      AND (r.territories = 'WW'
           OR (sqlc.arg(country)::text ~ '^[A-Z]{2}$' AND sqlc.arg(country)::text NOT IN ('WW', 'XX', 'ZZ', 'EU', 'AP', 'UN', 'QO')
               AND sqlc.arg(country)::text = ANY (string_to_array(r.territories, ',')))))
ORDER BY c.created_at DESC, c.id DESC
LIMIT sqlc.arg(lim)::int;

-- Видимые комментарии опубликованных статей (published_at <= now()), автор существует и не заблокирован.
-- name: ListFeedArticleComments :many
SELECT 'article_comment'::text AS kind, c.created_at AS at, c.id AS item_id,
       ''::text AS anime_slug, ''::text AS anime_title, ''::text AS anime_title_en,
       0::int AS episode_number, ''::text AS episode_title, ''::text AS episode_title_en,
       a.slug AS article_slug, a.title AS article_title, coalesce(a.title_en, '')::text AS article_title_en,
       c.body,
       coalesce(u.nickname, '')::text AS nickname,
       (CASE WHEN sqlc.arg(profiles)::bool AND u.profile_public THEN coalesce(u.public_id, '') ELSE '' END)::text AS public_id,
       (CASE WHEN sqlc.arg(profiles)::bool AND u.profile_public THEN coalesce(u.avatar_key, '') ELSE '' END)::text AS avatar_key
FROM article_comments c
JOIN viewer_users u ON u.id = c.viewer_id AND NOT u.disabled
JOIN articles a ON a.id = c.article_id AND a.status = 'published' AND a.published_at <= now()
WHERE sqlc.arg(enabled)::bool
  AND c.hidden_at IS NULL AND c.deleted_at IS NULL
  AND NOT EXISTS (SELECT 1 FROM viewer_mutes m WHERE m.user_id = sqlc.arg(viewer_id)::bigint AND m.muted_user_id = u.id)
ORDER BY c.created_at DESC, c.id DESC
LIMIT sqlc.arg(lim)::int;

-- Избранное только зрителей с открытым профилем и открытым избранным (двойной opt-in), не заблокированных.
-- name: ListFeedFavorites :many
SELECT 'favorite'::text AS kind, f.created_at AS at, f.id AS item_id,
       a.slug AS anime_slug, a.title AS anime_title, a.title_en AS anime_title_en,
       0::int AS episode_number, ''::text AS episode_title, ''::text AS episode_title_en,
       ''::text AS article_slug, ''::text AS article_title, ''::text AS article_title_en,
       ''::text AS body,
       coalesce(u.nickname, '')::text AS nickname,
       (CASE WHEN sqlc.arg(profiles)::bool AND u.profile_public THEN coalesce(u.public_id, '') ELSE '' END)::text AS public_id,
       (CASE WHEN sqlc.arg(profiles)::bool AND u.profile_public THEN coalesce(u.avatar_key, '') ELSE '' END)::text AS avatar_key
FROM viewer_favorites f
JOIN viewer_users u ON u.id = f.viewer_id AND u.profile_public AND u.favorites_public AND NOT u.disabled
JOIN anime a ON a.id = f.anime_id AND a.status = 'published'
WHERE sqlc.arg(enabled)::bool
  AND NOT EXISTS (SELECT 1 FROM viewer_mutes m WHERE m.user_id = sqlc.arg(viewer_id)::bigint AND m.muted_user_id = u.id)
  AND EXISTS ( -- права посетителя, не владельца избранного
    SELECT 1 FROM content_rights r
    WHERE r.anime_id = a.id
      AND r.state = 'approved' AND r.valid_from <= current_date AND (r.valid_until IS NULL OR r.valid_until >= current_date)
      AND 'stream' = ANY (string_to_array(r.uses, ','))
      AND (r.territories = 'WW'
           OR (sqlc.arg(country)::text ~ '^[A-Z]{2}$' AND sqlc.arg(country)::text NOT IN ('WW', 'XX', 'ZZ', 'EU', 'AP', 'UN', 'QO')
               AND sqlc.arg(country)::text = ANY (string_to_array(r.territories, ',')))))
ORDER BY f.created_at DESC, f.id DESC
LIMIT sqlc.arg(lim)::int;

-- name: ListFeedArticles :many
SELECT 'article'::text AS kind, a.published_at AS at, a.id AS item_id,
       ''::text AS anime_slug, ''::text AS anime_title, ''::text AS anime_title_en,
       0::int AS episode_number, ''::text AS episode_title, ''::text AS episode_title_en,
       a.slug AS article_slug, a.title AS article_title, coalesce(a.title_en, '')::text AS article_title_en,
       ''::text AS body, ''::text AS nickname, ''::text AS public_id, ''::text AS avatar_key
FROM articles a
WHERE sqlc.arg(enabled)::bool
  AND a.status = 'published' AND a.published_at <= now()
ORDER BY a.published_at DESC, a.id DESC
LIMIT sqlc.arg(lim)::int;
