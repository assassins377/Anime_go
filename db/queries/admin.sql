-- Админка каталога и журнал (ADR 0007). Рантайм (goanime_app), только под повышенной сессией.
-- Каждое изменение и его запись в журнал выполняются в одной транзакции (internal/manage).

-- name: AdminListAnime :many
SELECT a.id, a.slug, a.title, a.kind, a.year, a.status, a.updated_at,
       (SELECT count(*) FROM episodes e WHERE e.anime_id = a.id)::int AS episodes
FROM anime a
WHERE sqlc.arg(q)::text = '' OR a.title ILIKE '%' || sqlc.arg(q)::text || '%' OR a.slug ILIKE '%' || sqlc.arg(q)::text || '%'
ORDER BY a.updated_at DESC, a.id DESC
LIMIT sqlc.arg(lim) OFFSET sqlc.arg(off);

-- name: AdminCountAnime :one
SELECT count(*)::int FROM anime a
WHERE sqlc.arg(q)::text = '' OR a.title ILIKE '%' || sqlc.arg(q)::text || '%' OR a.slug ILIKE '%' || sqlc.arg(q)::text || '%';

-- name: AdminGetAnime :one
SELECT id, slug, title, synopsis, kind, year, age_rating, release_status, status, published_at, created_at, updated_at
FROM anime WHERE id = $1;

-- name: AdminCreateAnime :one
INSERT INTO anime (slug, title, synopsis, kind, year, age_rating, release_status)
VALUES ($1, $2, $3, $4, $5, $6, $7)
RETURNING id;

-- name: AdminUpdateAnime :execrows
UPDATE anime SET title = $2, synopsis = $3, kind = $4, year = $5, age_rating = $6, release_status = $7, updated_at = now()
WHERE id = $1;

-- name: AdminSetAnimeStatus :execrows
UPDATE anime SET status = sqlc.arg(status),
  published_at = CASE WHEN sqlc.arg(status) = 'published'::content_status THEN coalesce(published_at, now()) ELSE NULL END,
  updated_at = now()
WHERE id = sqlc.arg(id) AND status <> sqlc.arg(status);

-- name: AdminDeleteAnime :one
DELETE FROM anime WHERE id = $1 RETURNING slug, title;

-- name: AdminListEpisodes :many
SELECT id, number, title, status, published_at, updated_at
FROM episodes WHERE anime_id = $1 ORDER BY number;

-- name: AdminGetEpisode :one
SELECT e.id, e.anime_id, e.number, e.title, e.status, e.published_at, e.updated_at, a.title AS anime_title, a.slug AS anime_slug
FROM episodes e JOIN anime a ON a.id = e.anime_id
WHERE e.id = $1;

-- name: AdminCreateEpisode :one
INSERT INTO episodes (anime_id, number, title) VALUES ($1, $2, $3) RETURNING id;

-- name: AdminUpdateEpisode :execrows
UPDATE episodes SET number = $2, title = $3, updated_at = now() WHERE id = $1;

-- name: AdminSetEpisodeStatus :execrows
UPDATE episodes SET status = sqlc.arg(status),
  published_at = CASE WHEN sqlc.arg(status) = 'published'::content_status THEN coalesce(published_at, now()) ELSE NULL END,
  updated_at = now()
WHERE id = sqlc.arg(id) AND status <> sqlc.arg(status);

-- name: AdminDeleteEpisode :one
DELETE FROM episodes WHERE id = $1 RETURNING anime_id, number;

-- name: InsertAdminAudit :exec
INSERT INTO admin_audit_log (actor_id, actor, action, object_type, object_id, ip, details)
VALUES ($1, $2, $3, $4, $5, $6, $7);

-- name: ListAdminAudit :many
SELECT id, at, actor, action, object_type, object_id, ip, details
FROM admin_audit_log
WHERE (sqlc.arg(before)::bigint = 0 OR id < sqlc.arg(before)::bigint)
ORDER BY id DESC
LIMIT sqlc.arg(lim);
