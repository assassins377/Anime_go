-- Список «Буду смотреть» (L3, ADR 0080). Владелец (viewer_id) всегда из сессии.

-- name: AnimeOnWatchlist :one
SELECT EXISTS(
  SELECT 1 FROM viewer_watchlist
  WHERE viewer_id = sqlc.arg(viewer_id) AND anime_id = sqlc.arg(anime_id)
);

-- name: AddWatchlist :execrows
INSERT INTO viewer_watchlist (viewer_id, anime_id)
VALUES (sqlc.arg(viewer_id), sqlc.arg(anime_id))
ON CONFLICT (viewer_id, anime_id) DO NOTHING;

-- name: RemoveWatchlist :execrows
DELETE FROM viewer_watchlist
WHERE viewer_id = sqlc.arg(viewer_id) AND anime_id = sqlc.arg(anime_id);

-- name: RemoveWatchlistByEpisode :exec
DELETE FROM viewer_watchlist w
USING episodes e
WHERE w.viewer_id = sqlc.arg(viewer_id)
  AND e.id = sqlc.arg(episode_id)
  AND w.anime_id = e.anime_id;

-- name: AnimeHasWatchProgress :one
SELECT EXISTS(
  SELECT 1 FROM viewer_watch_progress p
  JOIN episodes e ON e.id = p.episode_id
  WHERE p.user_id = sqlc.arg(viewer_id) AND e.anime_id = sqlc.arg(anime_id)
);

-- name: GetWatchlistPublic :one
SELECT watchlist_public FROM viewer_users
WHERE id = sqlc.arg(id) AND NOT disabled;

-- name: SetWatchlistPublic :exec
UPDATE viewer_users
SET watchlist_public = sqlc.arg(is_public)::bool
WHERE id = sqlc.arg(id) AND NOT disabled;

-- Свой список: только опубликованное с действующими правами stream в стране зрителя.
-- name: ListViewerWatchlist :many
SELECT w.id, a.id AS anime_id, a.slug, a.title, a.title_en, a.kind, a.year, a.age_rating, a.release_status
FROM viewer_watchlist w
JOIN anime a ON a.id = w.anime_id
WHERE w.viewer_id = sqlc.arg(viewer_id)
  AND a.status = 'published'
  AND (sqlc.arg(before_id)::bigint = 0 OR w.id < sqlc.arg(before_id)::bigint)
  AND EXISTS ( -- права действуют и покрывают страну зрителя или весь мир (ADR 0015, ADR 0022, ADR 0080)
    SELECT 1 FROM content_rights r
    WHERE r.anime_id = a.id
      AND r.state = 'approved' AND r.valid_from <= current_date AND (r.valid_until IS NULL OR r.valid_until >= current_date)
      AND 'stream' = ANY (string_to_array(r.uses, ','))
      AND (r.territories = 'WW'
           OR (sqlc.arg(country)::text ~ '^[A-Z]{2}$' AND sqlc.arg(country)::text NOT IN ('WW', 'XX', 'ZZ', 'EU', 'AP', 'UN', 'QO')
               AND sqlc.arg(country)::text = ANY (string_to_array(r.territories, ',')))))
ORDER BY w.id DESC
LIMIT sqlc.arg(lim);

-- Публичный список: только если профиль и список открыты; фильтр прав — страна посетителя.
-- name: ListPublicWatchlist :many
SELECT w.id, a.id AS anime_id, a.slug, a.title, a.title_en, a.kind, a.year, a.age_rating, a.release_status
FROM viewer_watchlist w
JOIN anime a ON a.id = w.anime_id
JOIN viewer_users u ON u.id = w.viewer_id
WHERE u.public_id = sqlc.arg(public_id)::text
  AND u.profile_public AND u.watchlist_public AND NOT u.disabled
  AND a.status = 'published'
  AND (sqlc.arg(before_id)::bigint = 0 OR w.id < sqlc.arg(before_id)::bigint)
  AND EXISTS ( -- права посетителя, не владельца профиля
    SELECT 1 FROM content_rights r
    WHERE r.anime_id = a.id
      AND r.state = 'approved' AND r.valid_from <= current_date AND (r.valid_until IS NULL OR r.valid_until >= current_date)
      AND 'stream' = ANY (string_to_array(r.uses, ','))
      AND (r.territories = 'WW'
           OR (sqlc.arg(country)::text ~ '^[A-Z]{2}$' AND sqlc.arg(country)::text NOT IN ('WW', 'XX', 'ZZ', 'EU', 'AP', 'UN', 'QO')
               AND sqlc.arg(country)::text = ANY (string_to_array(r.territories, ',')))))
ORDER BY w.id DESC
LIMIT sqlc.arg(lim);
