-- Избранное зрителя (L3, ADR 0056). Владелец (viewer_id) всегда из сессии.

-- name: AnimeFavorited :one
SELECT EXISTS(
  SELECT 1 FROM viewer_favorites
  WHERE viewer_id = sqlc.arg(viewer_id) AND anime_id = sqlc.arg(anime_id)
);

-- name: AddFavorite :execrows
INSERT INTO viewer_favorites (viewer_id, anime_id)
VALUES (sqlc.arg(viewer_id), sqlc.arg(anime_id))
ON CONFLICT (viewer_id, anime_id) DO NOTHING;

-- name: RemoveFavorite :execrows
DELETE FROM viewer_favorites
WHERE viewer_id = sqlc.arg(viewer_id) AND anime_id = sqlc.arg(anime_id);

-- name: GetFavoritesPublic :one
SELECT favorites_public FROM viewer_users
WHERE id = sqlc.arg(id) AND NOT disabled;

-- name: SetFavoritesPublic :exec
UPDATE viewer_users
SET favorites_public = sqlc.arg(is_public)::bool
WHERE id = sqlc.arg(id) AND NOT disabled;

-- Список своего избранного: только опубликованное с действующими правами stream в стране зрителя.
-- name: ListViewerFavorites :many
SELECT f.id, a.id AS anime_id, a.slug, a.title, a.title_en, a.kind, a.year, a.age_rating, a.release_status
FROM viewer_favorites f
JOIN anime a ON a.id = f.anime_id
WHERE f.viewer_id = sqlc.arg(viewer_id)
  AND a.status = 'published'
  AND (sqlc.arg(before_id)::bigint = 0 OR f.id < sqlc.arg(before_id)::bigint)
  AND EXISTS ( -- права действуют и покрывают страну зрителя или весь мир (ADR 0015, ADR 0022, ADR 0056)
    SELECT 1 FROM content_rights r
    WHERE r.anime_id = a.id
      AND r.state = 'approved' AND r.valid_from <= current_date AND (r.valid_until IS NULL OR r.valid_until >= current_date)
      AND 'stream' = ANY (string_to_array(r.uses, ','))
      AND (r.territories = 'WW'
           OR (sqlc.arg(country)::text ~ '^[A-Z]{2}$' AND sqlc.arg(country)::text NOT IN ('WW', 'XX', 'ZZ', 'EU', 'AP', 'UN', 'QO')
               AND sqlc.arg(country)::text = ANY (string_to_array(r.territories, ',')))))
ORDER BY f.id DESC
LIMIT sqlc.arg(lim);

-- Публичный список: только если профиль и избранное открыты; фильтр прав — страна посетителя.
-- name: ListPublicFavorites :many
SELECT f.id, a.id AS anime_id, a.slug, a.title, a.title_en, a.kind, a.year, a.age_rating, a.release_status
FROM viewer_favorites f
JOIN anime a ON a.id = f.anime_id
JOIN viewer_users u ON u.id = f.viewer_id
WHERE u.public_id = sqlc.arg(public_id)::text
  AND u.profile_public AND u.favorites_public AND NOT u.disabled
  AND a.status = 'published'
  AND (sqlc.arg(before_id)::bigint = 0 OR f.id < sqlc.arg(before_id)::bigint)
  AND EXISTS ( -- права посетителя, не владельца профиля
    SELECT 1 FROM content_rights r
    WHERE r.anime_id = a.id
      AND r.state = 'approved' AND r.valid_from <= current_date AND (r.valid_until IS NULL OR r.valid_until >= current_date)
      AND 'stream' = ANY (string_to_array(r.uses, ','))
      AND (r.territories = 'WW'
           OR (sqlc.arg(country)::text ~ '^[A-Z]{2}$' AND sqlc.arg(country)::text NOT IN ('WW', 'XX', 'ZZ', 'EU', 'AP', 'UN', 'QO')
               AND sqlc.arg(country)::text = ANY (string_to_array(r.territories, ',')))))
ORDER BY f.id DESC
LIMIT sqlc.arg(lim);
