-- Планы запросов каталога/поиска (короткие строки и сочетания фильтров). Только чтение.
--   psql "$ADMIN_DATABASE_URL" -X -f scripts/db/explain-catalog.sql > /tmp/explain.txt
-- Шаблоны q — как их строит catalog.SearchPattern: < 3 символов → 'xx%', иначе '%xxx%'.
\pset footer off
\set f 'a.status = ''published'''
\echo '== поиск: 1 символ (префикс)'
EXPLAIN (ANALYZE, BUFFERS, COSTS OFF) SELECT count(*) FROM anime a WHERE :f AND a.title ILIKE 'в%';
\echo '== поиск: 2 символа (префикс)'
EXPLAIN (ANALYZE, BUFFERS, COSTS OFF) SELECT count(*) FROM anime a WHERE :f AND (a.title ILIKE 'во%' OR (E'\n' || a.alt_titles) ILIKE E'%\nво%');
\echo '== поиск: 2 символа как подстрока (так больше НЕ делается: нет триграмм, полный проход индекса)'
EXPLAIN (ANALYZE, BUFFERS, COSTS OFF) SELECT count(*) FROM anime a WHERE :f AND a.title ILIKE '%во%';
\echo '== поиск: подстрока 3+'
EXPLAIN (ANALYZE, BUFFERS, COSTS OFF) SELECT count(*) FROM anime a WHERE :f AND (a.title ILIKE '%вож%' OR (E'\n' || a.alt_titles) ILIKE '%вож%');
\echo '== поиск + сортировка title, страница 1'
EXPLAIN (ANALYZE, BUFFERS, COSTS OFF) SELECT a.id FROM anime a WHERE :f AND a.title ILIKE '%ова%' ORDER BY a.title, a.id LIMIT 24;
\echo '== kind + year'
EXPLAIN (ANALYZE, BUFFERS, COSTS OFF) SELECT a.id FROM anime a WHERE :f AND a.kind = 'tv' AND a.year = 2023 ORDER BY a.published_at DESC, a.id DESC LIMIT 24;
\echo '== genre + release_status + sort=year'
EXPLAIN (ANALYZE, BUFFERS, COSTS OFF) SELECT a.id FROM anime a WHERE :f AND a.release_status = 'completed'
  AND EXISTS (SELECT 1 FROM anime_genres ag JOIN genres g ON g.id = ag.genre_id WHERE ag.anime_id = a.id AND g.slug = 'drama')
  ORDER BY a.year DESC, a.id DESC LIMIT 24;
\echo '== последняя страница (OFFSET 11976, page=500)'
EXPLAIN (ANALYZE, BUFFERS, COSTS OFF) SELECT a.id FROM anime a WHERE :f ORDER BY a.published_at DESC, a.id DESC LIMIT 24 OFFSET 11976;
\echo '== фильтры: жанры со счётчиками (кэшируются в приложении, APP_FACET_TTL)'
EXPLAIN (ANALYZE, BUFFERS, COSTS OFF) SELECT g.slug, count(a.id) FROM genres g
  LEFT JOIN anime_genres ag ON ag.genre_id = g.id LEFT JOIN anime a ON a.id = ag.anime_id AND a.status = 'published' GROUP BY g.slug;
\echo '== поиск по «Другим названиям» (00012): frieren'
EXPLAIN (ANALYZE, BUFFERS, COSTS OFF) SELECT count(*) FROM anime a WHERE :f AND (a.title ILIKE '%frieren%' OR (E'\n' || a.alt_titles) ILIKE '%frieren%');

\echo '== sort=rating (порог показа средней, оценки отключённых не учитываются)'
EXPLAIN (ANALYZE, BUFFERS, COSTS OFF)
SELECT a.id
FROM anime a
LEFT JOIN LATERAL (
  SELECT count(*)::int AS votes, avg(r.score)::float8 AS avg_score
  FROM anime_ratings r
  JOIN viewer_users v ON v.id = r.user_id AND NOT v.disabled
  WHERE r.anime_id = a.id AND 'rating' = 'rating'
) rs ON TRUE
WHERE a.status = 'published'
ORDER BY
  CASE WHEN COALESCE(rs.votes, 0) >= 3 THEN 0 ELSE 1 END ASC,
  CASE WHEN COALESCE(rs.votes, 0) >= 3 THEN rs.avg_score END DESC NULLS LAST,
  CASE WHEN COALESCE(rs.votes, 0) >= 3 THEN rs.votes END DESC NULLS LAST,
  a.published_at DESC, a.id DESC
LIMIT 24;
\echo '== sort=new: LATERAL-подзапрос оценок выключен (тот же ListCatalog, sort <> rating)'
EXPLAIN (ANALYZE, BUFFERS, COSTS OFF)
SELECT a.id
FROM anime a
LEFT JOIN LATERAL (
  SELECT count(*)::int AS votes, avg(r.score)::float8 AS avg_score
  FROM anime_ratings r
  JOIN viewer_users v ON v.id = r.user_id AND NOT v.disabled
  WHERE r.anime_id = a.id AND 'new' = 'rating'
) rs ON TRUE
WHERE a.status = 'published'
ORDER BY a.published_at DESC, a.id DESC
LIMIT 24;
\echo '== sort=popular (сумма anime_view_daily за 30 суток UTC, LATERAL только при popular)'
EXPLAIN (ANALYZE, BUFFERS, COSTS OFF)
SELECT a.id
FROM anime a
LEFT JOIN LATERAL (
  SELECT COALESCE(SUM(d.views), 0)::bigint AS views
  FROM anime_view_daily d
  WHERE d.anime_id = a.id AND 'popular' = 'popular'
    AND d.day >= ((now() AT TIME ZONE 'UTC')::date - 29)
) pv ON TRUE
WHERE a.status = 'published'
ORDER BY COALESCE(pv.views, 0) DESC, a.published_at DESC, a.id DESC
LIMIT 24;
\echo '== sort=new: LATERAL-подзапрос просмотров выключен (тот же ListCatalog, sort <> popular)'
EXPLAIN (ANALYZE, BUFFERS, COSTS OFF)
SELECT a.id
FROM anime a
LEFT JOIN LATERAL (
  SELECT COALESCE(SUM(d.views), 0)::bigint AS views
  FROM anime_view_daily d
  WHERE d.anime_id = a.id AND 'new' = 'popular'
    AND d.day >= ((now() AT TIME ZONE 'UTC')::date - 29)
) pv ON TRUE
WHERE a.status = 'published'
ORDER BY a.published_at DESC, a.id DESC
LIMIT 24;
