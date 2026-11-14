-- Прогресс просмотра и история (L3, этап 2; ADR 0017). Владелец (user_id) всегда из сессии.

-- Сохранение: только для серии, которую сейчас можно смотреть из страны зрителя (как PlayableHLS). 0 строк — нельзя.
-- name: UpsertWatchProgress :execrows
INSERT INTO viewer_watch_progress (user_id, episode_id, position_sec, duration_sec)
SELECT sqlc.arg(user_id), e.id, sqlc.arg(position_sec), sqlc.arg(duration_sec)
FROM episodes e
JOIN anime a ON a.id = e.anime_id
JOIN media_sources s ON s.episode_id = e.id
WHERE e.id = sqlc.arg(episode_id) AND e.status = 'published' AND a.status = 'published' AND s.hls_key IS NOT NULL
  AND EXISTS ( -- права действуют и покрывают страну зрителя или весь мир (ADR 0015, ADR 0022)
    SELECT 1 FROM content_rights r
    WHERE r.anime_id = e.anime_id AND (r.episode_id IS NULL OR r.episode_id = e.id)
      AND r.state = 'approved' AND r.valid_from <= current_date AND (r.valid_until IS NULL OR r.valid_until >= current_date)
      AND 'stream' = ANY (string_to_array(r.uses, ',')) -- способ stream обязателен (ADR 0025)
      AND (r.territories = 'WW'
           OR (sqlc.arg(country)::text ~ '^[A-Z]{2}$' AND sqlc.arg(country)::text NOT IN ('WW', 'XX', 'ZZ', 'EU', 'AP', 'UN', 'QO') -- как geoip.Code
               AND sqlc.arg(country)::text = ANY (string_to_array(r.territories, ',')))))
ON CONFLICT (user_id, episode_id) DO UPDATE
  SET position_sec = EXCLUDED.position_sec, duration_sec = EXCLUDED.duration_sec, updated_at = now(),
      continue_hidden_at = NULL;

-- name: GetWatchProgress :one
SELECT position_sec, duration_sec FROM viewer_watch_progress
WHERE user_id = sqlc.arg(user_id) AND episode_id = sqlc.arg(episode_id);

-- Последние просмотры: только опубликованные серии опубликованных тайтлов (снятое не всплывает).
-- name: ListWatchHistory :many
SELECT p.episode_id, p.position_sec, p.duration_sec, p.updated_at,
       e.number AS episode_number, a.slug AS anime_slug, a.title AS anime_title, a.title_en AS anime_title_en
FROM viewer_watch_progress p
JOIN episodes e ON e.id = p.episode_id
JOIN anime a ON a.id = e.anime_id
WHERE p.user_id = sqlc.arg(user_id) AND e.status = 'published' AND a.status = 'published'
ORDER BY p.updated_at DESC, p.episode_id DESC
LIMIT sqlc.arg(lim);

-- name: ClearWatchHistory :execrows
DELETE FROM viewer_watch_progress WHERE user_id = sqlc.arg(user_id);

-- Одна карточка «Убрать»: скрыть свою строку, прогресс и историю не трогать. 0 строк — нет или чужой id.
-- name: HideContinueWatching :execrows
UPDATE viewer_watch_progress
SET continue_hidden_at = now()
WHERE user_id = sqlc.arg(user_id) AND episode_id = sqlc.arg(episode_id);


-- Незавершённые серии для блока «Продолжить просмотр» (ADR 0030): те же пороги, что ResumeAt,
-- и та же проверка «сейчас можно смотреть», что у UpsertWatchProgress / PlayableHLS.
-- name: ListContinueWatching :many
SELECT p.episode_id, p.position_sec, p.duration_sec, p.updated_at,
       e.number AS episode_number, a.id AS anime_id, a.slug AS anime_slug, a.title AS anime_title, a.title_en AS anime_title_en
FROM viewer_watch_progress p
JOIN episodes e ON e.id = p.episode_id
JOIN anime a ON a.id = e.anime_id
JOIN media_sources s ON s.episode_id = e.id
WHERE p.user_id = sqlc.arg(user_id)
  AND e.status = 'published' AND a.status = 'published'
  AND s.hls_key IS NOT NULL
  AND p.continue_hidden_at IS NULL
  AND p.position_sec >= 10
  AND (p.duration_sec = 0 OR p.position_sec <= p.duration_sec - 30)
  AND EXISTS (
    SELECT 1 FROM content_rights r
    WHERE r.anime_id = e.anime_id AND (r.episode_id IS NULL OR r.episode_id = e.id)
      AND r.state = 'approved' AND r.valid_from <= current_date AND (r.valid_until IS NULL OR r.valid_until >= current_date)
      AND 'stream' = ANY (string_to_array(r.uses, ','))
      AND (r.territories = 'WW'
           OR (sqlc.arg(country)::text ~ '^[A-Z]{2}$' AND sqlc.arg(country)::text NOT IN ('WW', 'XX', 'ZZ', 'EU', 'AP', 'UN', 'QO')
               AND sqlc.arg(country)::text = ANY (string_to_array(r.territories, ',')))))
ORDER BY p.updated_at DESC, p.episode_id DESC
LIMIT sqlc.arg(lim);

-- Играемые серии тайтла и прогресс зрителя — кнопка «Продолжить» (ADR 0044).
-- name: ListPlayableAnimeProgress :many
SELECT e.id AS episode_id, e.number AS episode_number,
       p.position_sec, p.duration_sec, p.updated_at
FROM episodes e
JOIN anime a ON a.id = e.anime_id
JOIN media_sources s ON s.episode_id = e.id
LEFT JOIN viewer_watch_progress p ON p.episode_id = e.id AND p.user_id = sqlc.arg(user_id)
WHERE a.slug = sqlc.arg(slug)
  AND e.status = 'published' AND a.status = 'published'
  AND s.hls_key IS NOT NULL
  AND EXISTS (
    SELECT 1 FROM content_rights r
    WHERE r.anime_id = e.anime_id AND (r.episode_id IS NULL OR r.episode_id = e.id)
      AND r.state = 'approved' AND r.valid_from <= current_date AND (r.valid_until IS NULL OR r.valid_until >= current_date)
      AND 'stream' = ANY (string_to_array(r.uses, ','))
      AND (r.territories = 'WW'
           OR (sqlc.arg(country)::text ~ '^[A-Z]{2}$' AND sqlc.arg(country)::text NOT IN ('WW', 'XX', 'ZZ', 'EU', 'AP', 'UN', 'QO')
               AND sqlc.arg(country)::text = ANY (string_to_array(r.territories, ',')))))
ORDER BY e.number, e.id;

-- Удалить свой прогресс всех серий одного тайтла. Чужие строки не затрагиваются.
-- name: ClearWatchHistoryForAnime :execrows
DELETE FROM viewer_watch_progress p
USING episodes e, anime a
WHERE p.episode_id = e.id AND e.anime_id = a.id
  AND p.user_id = sqlc.arg(user_id)
  AND a.slug = sqlc.arg(slug);
