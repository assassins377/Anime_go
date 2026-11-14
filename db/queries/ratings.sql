-- Оценки тайтлов (L4, флаг ratings; ADR 0031). Владелец (user_id) всегда из сессии, не из формы.
-- Оценки отключённых зрителей (viewer_users.disabled) в средней и счётчике не учитываются.

-- Поставить или изменить свою оценку. Только опубликованный тайтл, права на который сейчас действуют
-- в стране зрителя (как PlayableHLS, но по любому материалу тайтла). 0 строк — нельзя (404).
-- name: UpsertAnimeRating :execrows
INSERT INTO anime_ratings (user_id, anime_id, score)
SELECT sqlc.arg(user_id)::bigint, a.id, sqlc.arg(score)::smallint
FROM anime a
WHERE a.slug = sqlc.arg(slug) AND a.status = 'published'
  AND EXISTS ( -- права действуют и покрывают страну зрителя или весь мир (ADR 0015, ADR 0022)
    SELECT 1 FROM content_rights r
    WHERE r.anime_id = a.id
      AND r.state = 'approved' AND r.valid_from <= current_date AND (r.valid_until IS NULL OR r.valid_until >= current_date)
      AND 'stream' = ANY (string_to_array(r.uses, ',')) -- способ stream обязателен (ADR 0025)
      AND (r.territories = 'WW'
           OR (sqlc.arg(country)::text ~ '^[A-Z]{2}$' AND sqlc.arg(country)::text NOT IN ('WW', 'XX', 'ZZ', 'EU', 'AP', 'UN', 'QO') -- как geoip.Code
               AND sqlc.arg(country)::text = ANY (string_to_array(r.territories, ',')))))
ON CONFLICT (user_id, anime_id) DO UPDATE
  SET score = EXCLUDED.score, updated_at = now();

-- «Снять оценку»: только своя строка. 0 строк — оценки не было (тот же ответ).
-- name: DeleteAnimeRating :execrows
DELETE FROM anime_ratings r
USING anime a
WHERE r.user_id = sqlc.arg(user_id) AND r.anime_id = a.id AND a.slug = sqlc.arg(slug);

-- Своя оценка и можно ли оценивать сейчас (та же проверка прав, что у UpsertAnimeRating).
-- Нет строки — тайтл не опубликован.
-- name: GetAnimeRatingState :one
SELECT COALESCE((SELECT ar.score FROM anime_ratings ar WHERE ar.user_id = sqlc.arg(user_id)::bigint AND ar.anime_id = a.id), 0)::smallint AS mine,
  EXISTS (
    SELECT 1 FROM content_rights r
    WHERE r.anime_id = a.id
      AND r.state = 'approved' AND r.valid_from <= current_date AND (r.valid_until IS NULL OR r.valid_until >= current_date)
      AND 'stream' = ANY (string_to_array(r.uses, ','))
      AND (r.territories = 'WW'
           OR (sqlc.arg(country)::text ~ '^[A-Z]{2}$' AND sqlc.arg(country)::text NOT IN ('WW', 'XX', 'ZZ', 'EU', 'AP', 'UN', 'QO')
               AND sqlc.arg(country)::text = ANY (string_to_array(r.territories, ',')))))::bool AS allowed
FROM anime a
WHERE a.id = sqlc.arg(anime_id) AND a.status = 'published';

-- Средняя и число оценок нескольких тайтлов (карточки, страница тайтла). Тайтлов без оценок в ответе нет.
-- name: ListAnimeRatingSummaries :many
SELECT r.anime_id, count(*)::int AS votes, avg(r.score)::float8 AS avg_score
FROM anime_ratings r
JOIN viewer_users v ON v.id = r.user_id AND NOT v.disabled
WHERE r.anime_id = ANY (sqlc.arg(ids)::bigint[])
GROUP BY r.anime_id;

-- «Топ по оценкам» на главной: опубликованные тайтлы с не меньше min_votes оценками.
-- name: ListTopRatedAnime :many
SELECT a.id, a.slug, a.title, a.title_en, a.kind, a.year, a.age_rating, a.release_status, s.votes, s.avg_score
FROM (
  SELECT r.anime_id, count(*)::int AS votes, avg(r.score)::float8 AS avg_score
  FROM anime_ratings r
  JOIN viewer_users v ON v.id = r.user_id AND NOT v.disabled
  GROUP BY r.anime_id
  HAVING count(*) >= sqlc.arg(min_votes)::int
) s
JOIN anime a ON a.id = s.anime_id AND a.status = 'published'
ORDER BY s.avg_score DESC, s.votes DESC, a.id
LIMIT sqlc.arg(lim);
