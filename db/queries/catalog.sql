-- Публичные запросы видят только status = 'published'. Лимит пагинации ограничивается в коде (срез 6).

-- name: GetPublishedAnimeBySlug :one
SELECT id, slug, title, title_en, alt_titles, synopsis, synopsis_en, kind, year, age_rating, release_status, published_at
FROM anime
WHERE slug = $1 AND status = 'published';

-- name: ListLatestAnime :many
SELECT id, slug, title, title_en, kind, year, age_rating, release_status
FROM anime
WHERE status = 'published'
ORDER BY published_at DESC, id DESC
LIMIT $1 OFFSET $2;

-- name: ListFeaturedAnime :many
SELECT id, slug, title, title_en, kind, year, age_rating, release_status, featured_rank
FROM anime
WHERE status = 'published' AND featured_rank IS NOT NULL
ORDER BY featured_rank
LIMIT $1;

-- name: ListCatalog :many
-- Сортировка только из allowlist: new | year | title | rating | popular (параметр, а не подстановка в SQL).
-- sort=rating (ADR 0031): тайтлы с числом оценок ≥ min_shown (порог показа средней, rating.MinShown) —
-- по средней DESC, затем по числу оценок DESC; остальные — после них, по published_at DESC, id DESC.
-- Оценки отключённых зрителей не учитываются. JOIN по оценкам выполняется только при sort=rating
-- (одноразовый фильтр LATERAL: при иных сортировках подзапрос не читает anime_ratings).
-- sort=popular (ADR 0058): сумма anime_view_daily.views за последние popular_days календарных суток UTC
-- (включая сегодня), как окно «В тренде», но 30 дней; без просмотров — в конце; ничья —
-- published_at DESC, id DESC. Агрегат читается только при sort=popular (PK anime_id, day).
SELECT a.id, a.slug, a.title, a.title_en, a.kind, a.year, a.age_rating, a.release_status
FROM anime a
LEFT JOIN LATERAL (
  SELECT count(*)::int AS votes, avg(r.score)::float8 AS avg_score
  FROM anime_ratings r
  JOIN viewer_users v ON v.id = r.user_id AND NOT v.disabled
  WHERE r.anime_id = a.id AND sqlc.arg(sort)::text = 'rating'
) rs ON TRUE
LEFT JOIN LATERAL (
  SELECT COALESCE(SUM(d.views), 0)::bigint AS views
  FROM anime_view_daily d
  WHERE d.anime_id = a.id AND sqlc.arg(sort)::text = 'popular'
    AND d.day >= ((now() AT TIME ZONE 'UTC')::date - (sqlc.arg(popular_days)::int - 1))
) pv ON TRUE
WHERE a.status = 'published'
  AND (sqlc.narg(kind)::anime_kind IS NULL OR a.kind = sqlc.narg(kind)::anime_kind)
  AND (sqlc.narg(year)::smallint IS NULL OR a.year = sqlc.narg(year)::smallint)
  AND (sqlc.narg(release)::release_status IS NULL OR a.release_status = sqlc.narg(release)::release_status)
  AND (sqlc.narg(genre_slugs)::text[] IS NULL OR EXISTS (
        SELECT 1 FROM anime_genres ag JOIN genres g ON g.id = ag.genre_id
        WHERE ag.anime_id = a.id AND g.slug = ANY (sqlc.narg(genre_slugs)::text[])))
  AND (sqlc.narg(exclude_slugs)::text[] IS NULL OR NOT EXISTS (
        SELECT 1 FROM anime_genres ag JOIN genres g ON g.id = ag.genre_id
        WHERE ag.anime_id = a.id AND g.slug = ANY (sqlc.narg(exclude_slugs)::text[])))
  AND (sqlc.narg(studio_slugs)::text[] IS NULL OR EXISTS (
        SELECT 1 FROM anime_studios ast JOIN studios st ON st.id = ast.studio_id
        WHERE ast.anime_id = a.id AND st.slug = ANY (sqlc.narg(studio_slugs)::text[])))
  AND (sqlc.narg(year_from)::smallint IS NULL OR a.year >= sqlc.narg(year_from)::smallint)
  AND (sqlc.narg(year_to)::smallint IS NULL OR a.year <= sqlc.narg(year_to)::smallint)
  -- q — готовый шаблон ILIKE из catalog.SearchPattern: экранирован (% _ \), подстрока или префикс (короткий запрос);
  -- q_alt — тот же запрос по «Другим названиям» (catalog.AltSearchPattern), строки с ведущим \n (индекс 00012).
  AND (sqlc.narg(q)::text IS NULL OR a.title ILIKE sqlc.narg(q)::text
       OR a.title_en ILIKE sqlc.narg(q)::text
       OR (E'\n' || a.alt_titles) ILIKE sqlc.narg(q_alt)::text
       OR EXISTS (
            SELECT 1 FROM anime_genres ag JOIN genres g ON g.id = ag.genre_id
            WHERE ag.anime_id = a.id AND (g.name ILIKE sqlc.narg(q)::text OR g.name_en ILIKE sqlc.narg(q)::text))
       OR EXISTS (
            SELECT 1 FROM anime_studios ast JOIN studios st ON st.id = ast.studio_id
            WHERE ast.anime_id = a.id AND (st.name ILIKE sqlc.narg(q)::text OR st.name_en ILIKE sqlc.narg(q)::text)))
ORDER BY
  CASE WHEN sqlc.arg(sort)::text = 'year'  THEN a.year  END DESC,
  CASE WHEN sqlc.arg(sort)::text = 'title' AND NOT sqlc.arg(sort_en)::bool THEN a.title END ASC,
  CASE WHEN sqlc.arg(sort)::text = 'title' AND sqlc.arg(sort_en)::bool THEN COALESCE(NULLIF(btrim(a.title_en), ''), a.title) END ASC,
  CASE WHEN sqlc.arg(sort)::text = 'rating' THEN
    CASE WHEN COALESCE(rs.votes, 0) >= sqlc.arg(min_shown)::int THEN 0 ELSE 1 END
  END ASC,
  CASE WHEN sqlc.arg(sort)::text = 'rating' AND COALESCE(rs.votes, 0) >= sqlc.arg(min_shown)::int THEN rs.avg_score END DESC NULLS LAST,
  CASE WHEN sqlc.arg(sort)::text = 'rating' AND COALESCE(rs.votes, 0) >= sqlc.arg(min_shown)::int THEN rs.votes END DESC NULLS LAST,
  CASE WHEN sqlc.arg(sort)::text = 'popular' THEN COALESCE(pv.views, 0) END DESC,
  a.published_at DESC, a.id DESC
LIMIT sqlc.arg(lim) OFFSET sqlc.arg(off);

-- name: CountCatalog :one
SELECT count(*)
FROM anime a
WHERE a.status = 'published'
  AND (sqlc.narg(kind)::anime_kind IS NULL OR a.kind = sqlc.narg(kind)::anime_kind)
  AND (sqlc.narg(year)::smallint IS NULL OR a.year = sqlc.narg(year)::smallint)
  AND (sqlc.narg(release)::release_status IS NULL OR a.release_status = sqlc.narg(release)::release_status)
  AND (sqlc.narg(genre_slugs)::text[] IS NULL OR EXISTS (
        SELECT 1 FROM anime_genres ag JOIN genres g ON g.id = ag.genre_id
        WHERE ag.anime_id = a.id AND g.slug = ANY (sqlc.narg(genre_slugs)::text[])))
  AND (sqlc.narg(exclude_slugs)::text[] IS NULL OR NOT EXISTS (
        SELECT 1 FROM anime_genres ag JOIN genres g ON g.id = ag.genre_id
        WHERE ag.anime_id = a.id AND g.slug = ANY (sqlc.narg(exclude_slugs)::text[])))
  AND (sqlc.narg(studio_slugs)::text[] IS NULL OR EXISTS (
        SELECT 1 FROM anime_studios ast JOIN studios st ON st.id = ast.studio_id
        WHERE ast.anime_id = a.id AND st.slug = ANY (sqlc.narg(studio_slugs)::text[])))
  AND (sqlc.narg(year_from)::smallint IS NULL OR a.year >= sqlc.narg(year_from)::smallint)
  AND (sqlc.narg(year_to)::smallint IS NULL OR a.year <= sqlc.narg(year_to)::smallint)
  -- q — готовый шаблон ILIKE из catalog.SearchPattern: экранирован (% _ \), подстрока или префикс (короткий запрос);
  -- q_alt — тот же запрос по «Другим названиям» (catalog.AltSearchPattern), строки с ведущим \n (индекс 00012).
  AND (sqlc.narg(q)::text IS NULL OR a.title ILIKE sqlc.narg(q)::text
       OR a.title_en ILIKE sqlc.narg(q)::text
       OR (E'\n' || a.alt_titles) ILIKE sqlc.narg(q_alt)::text
       OR EXISTS (
            SELECT 1 FROM anime_genres ag JOIN genres g ON g.id = ag.genre_id
            WHERE ag.anime_id = a.id AND (g.name ILIKE sqlc.narg(q)::text OR g.name_en ILIKE sqlc.narg(q)::text))
       OR EXISTS (
            SELECT 1 FROM anime_studios ast JOIN studios st ON st.id = ast.studio_id
            WHERE ast.anime_id = a.id AND (st.name ILIKE sqlc.narg(q)::text OR st.name_en ILIKE sqlc.narg(q)::text)));

-- name: ListGenresWithCounts :many
SELECT g.slug, g.name, g.name_en, count(a.id) AS anime_count
FROM genres g
LEFT JOIN anime_genres ag ON ag.genre_id = g.id
LEFT JOIN anime a ON a.id = ag.anime_id AND a.status = 'published'
GROUP BY g.id
ORDER BY g.name;

-- name: ListYearsWithCounts :many
SELECT year, count(*) AS anime_count
FROM anime
WHERE status = 'published'
GROUP BY year
ORDER BY year DESC;

-- name: ListStudiosWithCounts :many
SELECT s.slug, s.name, s.name_en, count(a.id) AS anime_count
FROM studios s
LEFT JOIN anime_studios ast ON ast.studio_id = s.id
LEFT JOIN anime a ON a.id = ast.anime_id AND a.status = 'published'
GROUP BY s.id
ORDER BY s.name;

-- name: ListKindsWithCounts :many
SELECT kind, count(*) AS anime_count
FROM anime
WHERE status = 'published'
GROUP BY kind
ORDER BY kind;

-- name: ListGenresForAnime :many
SELECT g.slug, g.name, g.name_en
FROM genres g JOIN anime_genres ag ON ag.genre_id = g.id
WHERE ag.anime_id = $1
ORDER BY g.name;

-- name: ListStudiosForAnime :many
SELECT s.slug, s.name, s.name_en
FROM studios s JOIN anime_studios ast ON ast.studio_id = s.id
WHERE ast.anime_id = $1
ORDER BY s.name;

-- name: ListPublishedEpisodes :many
SELECT id, number, title, title_en, published_at
FROM episodes
WHERE anime_id = $1 AND status = 'published'
ORDER BY number;

-- name: GetPublishedEpisode :one
SELECT e.id, e.number, e.title, e.title_en, e.published_at
FROM episodes e JOIN anime a ON a.id = e.anime_id
WHERE a.slug = $1 AND a.status = 'published' AND e.number = $2 AND e.status = 'published';

-- Страница эпизода: только шапка тайтла, сам эпизод и номера соседей (без жанров/студий/связей/списка серий).
-- name: GetPublishedAnimeHeader :one
SELECT id, slug, title, title_en
FROM anime
WHERE slug = $1 AND status = 'published';

-- name: GetPublishedEpisodeByAnime :one
SELECT id, number, title, title_en, published_at
FROM episodes
WHERE anime_id = $1 AND number = $2 AND status = 'published';

-- Соседние опубликованные эпизоды по номеру; 0 — соседа нет.
-- Два независимых поиска по частичному индексу episodes_pub_number_idx (00009): каждый — один шаг по индексу
-- (ORDER BY … LIMIT 1), без агрегации по всем эпизодам тайтла.
-- name: GetEpisodeNeighbours :one
SELECT
  COALESCE((SELECT p.number FROM episodes p
            WHERE p.anime_id = sqlc.arg(anime_id) AND p.status = 'published' AND p.number < sqlc.arg(number)::int
            ORDER BY p.number DESC LIMIT 1), 0)::int AS prev_number,
  COALESCE((SELECT n.number FROM episodes n
            WHERE n.anime_id = sqlc.arg(anime_id) AND n.status = 'published' AND n.number > sqlc.arg(number)::int
            ORDER BY n.number ASC LIMIT 1), 0)::int AS next_number;

-- name: ListLatestEpisodes :many
SELECT e.number, e.title, e.title_en, e.published_at, a.id AS anime_id, a.slug AS anime_slug, a.title AS anime_title, a.title_en AS anime_title_en
FROM episodes e JOIN anime a ON a.id = e.anime_id
WHERE e.status = 'published' AND a.status = 'published'
ORDER BY e.published_at DESC, e.id DESC
LIMIT $1;

-- name: GetGenreBySlug :one
SELECT id, slug, name, name_en FROM genres WHERE slug = $1;

-- name: ListRelatedAnime :many
-- Только опубликованные связанные тайтлы; порядок — по виду связи, затем по году.
SELECT a.id, a.slug, a.title, a.title_en, a.kind, a.year, a.age_rating, a.release_status, r.kind AS relation
FROM anime_relations r JOIN anime a ON a.id = r.related_id
WHERE r.anime_id = $1 AND a.status = 'published'
ORDER BY r.kind, a.year, a.id;
