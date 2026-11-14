-- Статьи (L4, ADR 0034). Публичные выборки: published и published_at <= now().

-- name: ListPublicArticles :many
SELECT a.id, a.slug, a.title, a.title_en, a.lead, a.lead_en, a.published_at, a.anime_id,
       an.slug AS anime_slug, an.title AS anime_title, an.title_en AS anime_title_en
FROM articles a
LEFT JOIN anime an ON an.id = a.anime_id AND an.status = 'published'
WHERE a.status = 'published' AND a.published_at <= now()
  AND (sqlc.arg(year)::int = 0 OR EXTRACT(YEAR FROM a.published_at AT TIME ZONE 'UTC') = sqlc.arg(year)::int)
  AND (sqlc.arg(anime_slug)::text = '' OR an.slug = sqlc.arg(anime_slug)::text)
ORDER BY a.published_at DESC, a.id DESC
LIMIT sqlc.arg(lim) OFFSET sqlc.arg(off);

-- name: CountPublicArticles :one
SELECT count(*)
FROM articles a
LEFT JOIN anime an ON an.id = a.anime_id AND an.status = 'published'
WHERE a.status = 'published' AND a.published_at <= now()
  AND (sqlc.arg(year)::int = 0 OR EXTRACT(YEAR FROM a.published_at AT TIME ZONE 'UTC') = sqlc.arg(year)::int)
  AND (sqlc.arg(anime_slug)::text = '' OR an.slug = sqlc.arg(anime_slug)::text);

-- name: ListPublicArticleYears :many
SELECT DISTINCT EXTRACT(YEAR FROM published_at AT TIME ZONE 'UTC')::int AS year
FROM articles
WHERE status = 'published' AND published_at <= now()
ORDER BY year DESC;

-- name: ListPublicArticleTitles :many
SELECT DISTINCT an.slug, an.title, an.title_en
FROM articles a
JOIN anime an ON an.id = a.anime_id AND an.status = 'published'
WHERE a.status = 'published' AND a.published_at <= now()
ORDER BY an.title;

-- name: GetPublicArticle :one
SELECT a.id, a.slug, a.title, a.title_en, a.lead, a.lead_en, a.body, a.body_en, a.published_at, a.updated_at, a.anime_id,
       an.slug AS anime_slug, an.title AS anime_title, an.title_en AS anime_title_en, an.kind AS anime_kind,
       an.year AS anime_year, an.age_rating AS anime_age, an.release_status AS anime_release
FROM articles a
LEFT JOIN anime an ON an.id = a.anime_id AND an.status = 'published'
WHERE a.slug = $1 AND a.status = 'published' AND a.published_at <= now();

-- name: CountArticleLikes :one
SELECT count(*) FROM article_likes WHERE article_id = $1;

-- name: ArticleLikedBy :one
SELECT EXISTS(
  SELECT 1 FROM article_likes WHERE article_id = $1 AND user_id = $2
);

-- name: ArticleBookmarkedBy :one
SELECT EXISTS(
  SELECT 1 FROM article_bookmarks WHERE article_id = $1 AND user_id = $2
);

-- name: InsertArticleLike :exec
INSERT INTO article_likes (article_id, user_id) VALUES ($1, $2)
ON CONFLICT (article_id, user_id) DO NOTHING;

-- name: DeleteArticleLike :execrows
DELETE FROM article_likes WHERE article_id = $1 AND user_id = $2;

-- name: InsertArticleBookmark :exec
INSERT INTO article_bookmarks (article_id, user_id) VALUES ($1, $2)
ON CONFLICT (article_id, user_id) DO NOTHING;

-- name: DeleteArticleBookmark :execrows
DELETE FROM article_bookmarks WHERE article_id = $1 AND user_id = $2;

-- name: ListArticleBookmarks :many
SELECT a.id, a.slug, a.title, a.title_en, a.lead, a.lead_en, a.published_at, b.created_at
FROM article_bookmarks b
JOIN articles a ON a.id = b.article_id
WHERE b.user_id = $1
  AND a.status = 'published' AND a.published_at <= now()
ORDER BY b.created_at DESC, a.id DESC
LIMIT 100;

-- name: ListPublicComments :many
SELECT c.id, c.parent_id, c.body, c.created_at, c.edited_at, c.viewer_id,
       COALESCE(v.nickname, '') AS nickname
FROM article_comments c
LEFT JOIN viewer_users v ON v.id = c.viewer_id AND v.disabled = false
WHERE c.article_id = $1 AND c.hidden_at IS NULL AND c.deleted_at IS NULL
ORDER BY c.id;

-- name: InsertArticleComment :one
INSERT INTO article_comments (article_id, viewer_id, parent_id, body)
VALUES ($1, $2, $3, $4)
RETURNING id, created_at;

-- name: GetArticleComment :one
SELECT id, article_id, viewer_id, parent_id, body, hidden_at, deleted_at, created_at, edited_at
FROM article_comments WHERE id = $1;

-- name: UpdateArticleCommentBody :execrows
UPDATE article_comments
SET body = $2, updated_at = now(), edited_at = now()
WHERE id = $1 AND viewer_id = $3 AND hidden_at IS NULL AND deleted_at IS NULL
  AND created_at >= now() - interval '15 minutes';

-- name: SoftDeleteOwnComment :execrows
UPDATE article_comments
SET deleted_at = now(), updated_at = now()
WHERE id = $1 AND viewer_id = $2 AND deleted_at IS NULL;

-- name: ReportArticleComment :execrows
UPDATE article_comments
SET reported_at = COALESCE(reported_at, now()), reported_by = COALESCE(reported_by, $2), updated_at = now()
WHERE id = $1 AND hidden_at IS NULL AND deleted_at IS NULL;

-- Админка.

-- name: AdminListArticles :many
SELECT a.id, a.slug, a.title, a.status, a.published_at, a.updated_at,
       an.slug AS anime_slug, an.title AS anime_title, an.title_en AS anime_title_en
FROM articles a
LEFT JOIN anime an ON an.id = a.anime_id
WHERE (sqlc.arg(status)::text = '' OR a.status = sqlc.arg(status)::text)
  AND (sqlc.arg(q_like)::text = '' OR a.title ILIKE sqlc.arg(q_like)::text OR a.title_en ILIKE sqlc.arg(q_like)::text OR a.slug ILIKE sqlc.arg(q_like)::text)
ORDER BY a.id DESC
LIMIT sqlc.arg(lim) OFFSET sqlc.arg(off);

-- name: AdminCountArticles :one
SELECT count(*)
FROM articles a
WHERE (sqlc.arg(status)::text = '' OR a.status = sqlc.arg(status)::text)
  AND (sqlc.arg(q_like)::text = '' OR a.title ILIKE sqlc.arg(q_like)::text OR a.title_en ILIKE sqlc.arg(q_like)::text OR a.slug ILIKE sqlc.arg(q_like)::text);

-- name: AdminGetArticle :one
SELECT a.id, a.slug, a.title, a.title_en, a.lead, a.lead_en, a.body, a.body_en, a.anime_id, a.status, a.published_at,
       a.created_at, a.updated_at, a.created_by,
       an.slug AS anime_slug, an.title AS anime_title, an.title_en AS anime_title_en
FROM articles a
LEFT JOIN anime an ON an.id = a.anime_id
WHERE a.id = $1;

-- name: InsertArticle :one
INSERT INTO articles (slug, title, title_en, lead, lead_en, body, body_en, anime_id, status, published_at, created_by)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11)
RETURNING id;

-- name: UpdateArticle :execrows
UPDATE articles
SET slug = $2, title = $3, title_en = $4, lead = $5, lead_en = $6, body = $7, body_en = $8, anime_id = $9,
    status = $10, published_at = $11, updated_at = now()
WHERE id = $1;

-- name: InsertArticleRevision :exec
INSERT INTO article_revisions (article_id, action, slug, title, title_en, lead, lead_en, body, body_en, anime_id, status, published_at, actor_id, actor)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14);

-- name: ListArticleRevisions :many
SELECT id, action, slug, title, lead, status, published_at, actor, created_at
FROM article_revisions
WHERE article_id = $1
ORDER BY id DESC
LIMIT 100;

-- name: GetArticleRevision :one
SELECT id, article_id, action, slug, title, title_en, lead, lead_en, body, body_en, anime_id, status, published_at, actor, created_at
FROM article_revisions
WHERE id = $1 AND article_id = $2;

-- name: ListPublishedAnimeOptions :many
SELECT id, slug, title
FROM anime
WHERE status = 'published'
ORDER BY title, id;

-- name: AnimeIDBySlugPublished :one
SELECT id FROM anime WHERE slug = $1 AND status = 'published';

-- name: AdminListArticleComments :many
-- before: старше (id <), after: новее (id >), 0 — без границы. При after сортировка ASC, вызывающий разворачивает.
SELECT c.id, c.article_id, a.slug AS article_slug, a.title AS article_title,
       c.viewer_id, COALESCE(v.email, '') AS viewer_email, COALESCE(v.nickname, '') AS nickname,
       c.parent_id, c.body, c.hidden_at, c.deleted_at, c.reported_at, c.created_at
FROM article_comments c
JOIN articles a ON a.id = c.article_id
LEFT JOIN viewer_users v ON v.id = c.viewer_id
WHERE (sqlc.arg(filter)::text = '' OR
       (sqlc.arg(filter)::text = 'reported' AND c.reported_at IS NOT NULL AND c.hidden_at IS NULL AND c.deleted_at IS NULL) OR
       (sqlc.arg(filter)::text = 'hidden' AND c.hidden_at IS NOT NULL) OR
       (sqlc.arg(filter)::text = 'deleted' AND c.deleted_at IS NOT NULL) OR
       (sqlc.arg(filter)::text = 'visible' AND c.hidden_at IS NULL AND c.deleted_at IS NULL))
  AND (sqlc.arg(before)::bigint = 0 OR c.id < sqlc.arg(before)::bigint)
  AND (sqlc.arg(after)::bigint = 0 OR c.id > sqlc.arg(after)::bigint)
ORDER BY CASE WHEN sqlc.arg(after)::bigint <> 0 THEN c.id END ASC,
         CASE WHEN sqlc.arg(after)::bigint = 0 THEN c.id END DESC
LIMIT sqlc.arg(lim);

-- name: AdminHideComment :execrows
UPDATE article_comments
SET hidden_at = now(), hidden_by = $2, updated_at = now()
WHERE id = $1 AND hidden_at IS NULL;

-- name: AdminUnhideComment :execrows
UPDATE article_comments
SET hidden_at = NULL, hidden_by = NULL, updated_at = now()
WHERE id = $1 AND hidden_at IS NOT NULL;

-- name: AdminDeleteComment :execrows
UPDATE article_comments
SET deleted_at = now(), updated_at = now()
WHERE id = $1 AND deleted_at IS NULL;
