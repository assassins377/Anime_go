-- Автоматический «В тренде» (ADR 0040): запись уникального суточного просмотра и выборки для главной.
-- Даты — календарные сутки UTC. Права на просмотр — как у PlayableHLS / UpsertWatchProgress.

-- name: InsertUniqueView :one
WITH playable AS (
    SELECT e.anime_id
    FROM episodes e
    JOIN anime a ON a.id = e.anime_id AND a.status = 'published'
    JOIN media_sources s ON s.episode_id = e.id
    WHERE e.id = sqlc.arg(episode_id)
      AND e.status = 'published'
      AND s.hls_key IS NOT NULL
      AND EXISTS ( -- права действуют и покрывают страну зрителя или весь мир (ADR 0015, ADR 0022)
        SELECT 1 FROM content_rights r
        WHERE r.anime_id = e.anime_id AND (r.episode_id IS NULL OR r.episode_id = e.id)
          AND r.state = 'approved' AND r.valid_from <= current_date AND (r.valid_until IS NULL OR r.valid_until >= current_date)
          AND 'stream' = ANY (string_to_array(r.uses, ',')) -- способ stream обязателен (ADR 0025)
          AND (r.territories = 'WW'
               OR (sqlc.arg(country)::text ~ '^[A-Z]{2}$' AND sqlc.arg(country)::text NOT IN ('WW', 'XX', 'ZZ', 'EU', 'AP', 'UN', 'QO') -- как geoip.Code
                   AND sqlc.arg(country)::text = ANY (string_to_array(r.territories, ',')))))
),
ins AS (
    INSERT INTO anime_view_events (anime_id, viewed_on, viewer_hash)
    SELECT p.anime_id, (now() AT TIME ZONE 'UTC')::date, sqlc.arg(viewer_hash)
    FROM playable p
    ON CONFLICT (anime_id, viewed_on, viewer_hash) DO NOTHING
    RETURNING anime_id
),
agg AS (
    INSERT INTO anime_view_daily (anime_id, day, views)
    SELECT i.anime_id, (now() AT TIME ZONE 'UTC')::date, 1
    FROM ins i
    ON CONFLICT (anime_id, day) DO UPDATE SET views = anime_view_daily.views + 1
    RETURNING anime_id
)
SELECT
    EXISTS (SELECT 1 FROM playable) AS playable,
    EXISTS (SELECT 1 FROM ins) AS recorded;

-- name: ListTrendingAnime :many
SELECT a.id, a.slug, a.title, a.title_en, a.kind, a.year, a.age_rating, a.release_status,
       COALESCE(SUM(d.views), 0)::bigint AS views
FROM anime_view_daily d
JOIN anime a ON a.id = d.anime_id
WHERE a.status = 'published'
  AND d.day >= ((now() AT TIME ZONE 'UTC')::date - (sqlc.arg(days)::int - 1))
  AND EXISTS (
    SELECT 1 FROM episodes e
    JOIN media_sources s ON s.episode_id = e.id
    WHERE e.anime_id = a.id AND e.status = 'published' AND s.hls_key IS NOT NULL
      AND EXISTS (
        SELECT 1 FROM content_rights r
        WHERE r.anime_id = a.id AND (r.episode_id IS NULL OR r.episode_id = e.id)
          AND r.state = 'approved' AND r.valid_from <= current_date AND (r.valid_until IS NULL OR r.valid_until >= current_date)
          AND 'stream' = ANY (string_to_array(r.uses, ','))
          AND (r.territories = 'WW'
               OR (sqlc.arg(country)::text ~ '^[A-Z]{2}$' AND sqlc.arg(country)::text NOT IN ('WW', 'XX', 'ZZ', 'EU', 'AP', 'UN', 'QO')
                   AND sqlc.arg(country)::text = ANY (string_to_array(r.territories, ',')))))
  )
GROUP BY a.id
HAVING COALESCE(SUM(d.views), 0) > 0
ORDER BY SUM(d.views) DESC, a.published_at DESC, a.id DESC
LIMIT sqlc.arg(lim);

-- name: ListLatestStreamableAnime :many
SELECT a.id, a.slug, a.title, a.title_en, a.kind, a.year, a.age_rating, a.release_status
FROM anime a
WHERE a.status = 'published'
  AND EXISTS (
    SELECT 1 FROM episodes e
    JOIN media_sources s ON s.episode_id = e.id
    WHERE e.anime_id = a.id AND e.status = 'published' AND s.hls_key IS NOT NULL
      AND EXISTS (
        SELECT 1 FROM content_rights r
        WHERE r.anime_id = a.id AND (r.episode_id IS NULL OR r.episode_id = e.id)
          AND r.state = 'approved' AND r.valid_from <= current_date AND (r.valid_until IS NULL OR r.valid_until >= current_date)
          AND 'stream' = ANY (string_to_array(r.uses, ','))
          AND (r.territories = 'WW'
               OR (sqlc.arg(country)::text ~ '^[A-Z]{2}$' AND sqlc.arg(country)::text NOT IN ('WW', 'XX', 'ZZ', 'EU', 'AP', 'UN', 'QO')
                   AND sqlc.arg(country)::text = ANY (string_to_array(r.territories, ',')))))
  )
ORDER BY a.published_at DESC, a.id DESC
LIMIT sqlc.arg(lim);

-- name: DeleteOldViewEvents :execrows
DELETE FROM anime_view_events
WHERE viewed_on < ((now() AT TIME ZONE 'UTC')::date - sqlc.arg(retain_days)::int);

-- name: DeleteOldViewDaily :execrows
DELETE FROM anime_view_daily
WHERE day < ((now() AT TIME ZONE 'UTC')::date - sqlc.arg(retain_days)::int);

-- Статистика просмотров в админке (ADR 0060): суммы anime_view_daily за окно календарных суток UTC.
-- Нулевые дни дополняет приложение. Сырые события не читаются.

-- name: ListSiteViewDaily :many
SELECT d.day, COALESCE(SUM(d.views), 0)::bigint AS views
FROM anime_view_daily d
WHERE d.day >= ((now() AT TIME ZONE 'UTC')::date - (sqlc.arg(days)::int - 1))
GROUP BY d.day
ORDER BY d.day;

-- name: ListAnimeViewDaily :many
SELECT d.day, d.views
FROM anime_view_daily d
WHERE d.anime_id = sqlc.arg(anime_id)
  AND d.day >= ((now() AT TIME ZONE 'UTC')::date - (sqlc.arg(days)::int - 1))
ORDER BY d.day;
