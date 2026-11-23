-- Админка каталога и журнал (ADR 0007). Рантайм (goanime_app), только под повышенной сессией.
-- Каждое изменение и его запись в журнал выполняются в одной транзакции (internal/manage).

-- name: AdminListAnime :many
SELECT a.id, a.slug, a.title, a.kind, a.year, a.status, a.updated_at,
       (SELECT count(*) FROM episodes e WHERE e.anime_id = a.id)::int AS episodes
FROM anime a
WHERE sqlc.arg(q)::text = '' OR a.title ILIKE '%' || sqlc.arg(q)::text || '%' OR a.slug ILIKE '%' || sqlc.arg(q)::text || '%'
   OR a.alt_titles ILIKE '%' || sqlc.arg(q)::text || '%' OR a.title_en ILIKE '%' || sqlc.arg(q)::text || '%'
ORDER BY a.updated_at DESC, a.id DESC
LIMIT sqlc.arg(lim) OFFSET sqlc.arg(off);

-- name: AdminCountAnime :one
SELECT count(*)::int FROM anime a
WHERE sqlc.arg(q)::text = '' OR a.title ILIKE '%' || sqlc.arg(q)::text || '%' OR a.slug ILIKE '%' || sqlc.arg(q)::text || '%'
   OR a.alt_titles ILIKE '%' || sqlc.arg(q)::text || '%' OR a.title_en ILIKE '%' || sqlc.arg(q)::text || '%';

-- Прежний ключ постера берётся из этой строки (FOR UPDATE: параллельная замена ждёт).
-- name: AdminGetAnime :one
SELECT id, slug, title, title_en, alt_titles, synopsis, synopsis_en, kind, year, age_rating, release_status, status, published_at, created_at, updated_at,
       featured_rank, poster_key
FROM anime WHERE id = $1 FOR UPDATE;

-- name: AdminCreateAnime :one
INSERT INTO anime (slug, title, synopsis, kind, year, age_rating, release_status, alt_titles, title_en, synopsis_en)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)
RETURNING id;

-- name: AdminUpdateAnime :execrows
UPDATE anime SET title = $2, synopsis = $3, kind = $4, year = $5, age_rating = $6, release_status = $7, alt_titles = $8, title_en = $9, synopsis_en = $10, updated_at = now()
WHERE id = $1;

-- name: AdminSetAnimeStatus :execrows
UPDATE anime SET status = sqlc.arg(status),
  published_at = CASE WHEN sqlc.arg(status) = 'published'::content_status THEN coalesce(published_at, now()) ELSE NULL END,
  updated_at = now()
WHERE id = sqlc.arg(id) AND status <> sqlc.arg(status);

-- name: AdminDeleteAnime :one
DELETE FROM anime WHERE id = $1 RETURNING slug, title, poster_key;

-- name: AdminListEpisodes :many
SELECT id, number, title, title_en, status, published_at, updated_at
FROM episodes WHERE anime_id = $1 ORDER BY number;

-- name: AdminGetEpisode :one
SELECT e.id, e.anime_id, e.number, e.title, e.title_en, e.status, e.published_at, e.updated_at, a.title AS anime_title, a.slug AS anime_slug
FROM episodes e JOIN anime a ON a.id = e.anime_id
WHERE e.id = $1;

-- name: AdminCreateEpisode :one
INSERT INTO episodes (anime_id, number, title, title_en) VALUES ($1, $2, $3, $4) RETURNING id;

-- name: AdminUpdateEpisode :execrows
UPDATE episodes SET number = $2, title = $3, title_en = $4, updated_at = now() WHERE id = $1;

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

-- Этап 4 (ADR 0008).

-- name: AdminSetFeatured :execrows
UPDATE anime SET featured_rank = sqlc.narg(rank), updated_at = now() WHERE id = sqlc.arg(id);

-- name: AdminFeaturedHolder :one
SELECT id, title FROM anime WHERE featured_rank = $1;

-- name: AdminSetPoster :execrows
UPDATE anime SET poster_key = sqlc.narg(key), updated_at = now() WHERE id = sqlc.arg(id);

-- name: ListPosterKeys :many
SELECT slug, poster_key::text AS poster_key FROM anime WHERE poster_key IS NOT NULL;

-- name: AdminListGenres :many
SELECT g.id, g.slug, g.name, g.name_en, (SELECT count(*) FROM anime_genres x WHERE x.genre_id = g.id)::int AS uses
FROM genres g ORDER BY g.name, g.id;

-- name: AdminCreateGenre :one
INSERT INTO genres (slug, name, name_en) VALUES ($1, $2, $3) RETURNING id;

-- name: AdminRenameGenre :one
UPDATE genres SET name = $2, name_en = $3 WHERE id = $1 RETURNING slug;

-- name: AdminDeleteGenre :one
DELETE FROM genres WHERE id = $1 RETURNING slug, name;

-- name: AdminListStudios :many
SELECT s.id, s.slug, s.name, s.name_en, (SELECT count(*) FROM anime_studios x WHERE x.studio_id = s.id)::int AS uses
FROM studios s ORDER BY s.name, s.id;

-- name: AdminCreateStudio :one
INSERT INTO studios (slug, name, name_en) VALUES ($1, $2, $3) RETURNING id;

-- name: AdminRenameStudio :one
UPDATE studios SET name = $2, name_en = $3 WHERE id = $1 RETURNING slug;

-- name: AdminDeleteStudio :one
DELETE FROM studios WHERE id = $1 RETURNING slug, name;

-- name: AdminAnimeGenreIDs :many
SELECT genre_id FROM anime_genres WHERE anime_id = $1 ORDER BY genre_id;

-- name: AdminAnimeStudioIDs :many
SELECT studio_id FROM anime_studios WHERE anime_id = $1 ORDER BY studio_id;

-- name: AdminClearAnimeGenres :exec
DELETE FROM anime_genres WHERE anime_id = $1;

-- name: AdminAddAnimeGenres :exec
INSERT INTO anime_genres (anime_id, genre_id) SELECT sqlc.arg(anime_id), unnest(sqlc.arg(ids)::bigint[]);

-- name: AdminClearAnimeStudios :exec
DELETE FROM anime_studios WHERE anime_id = $1;

-- name: AdminAddAnimeStudios :exec
INSERT INTO anime_studios (anime_id, studio_id) SELECT sqlc.arg(anime_id), unnest(sqlc.arg(ids)::bigint[]);

-- name: AdminListRelations :many
SELECT r.related_id, r.kind, a.slug, a.title, a.status
FROM anime_relations r JOIN anime a ON a.id = r.related_id
WHERE r.anime_id = $1 ORDER BY a.title, a.id;

-- name: AdminGetAnimeIDBySlug :one
SELECT id FROM anime WHERE slug = $1;

-- name: AdminAddRelation :exec
INSERT INTO anime_relations (anime_id, related_id, kind) VALUES ($1, $2, $3);

-- name: AdminDeleteRelation :one
DELETE FROM anime_relations WHERE anime_id = $1 AND related_id = $2 RETURNING kind;

-- CLI (goanime_migrator): записи журнала старше cutoff; удаление разрешает триггер только владельцу
-- при SET LOCAL goanime.audit_purge = 'on' (ADR 0008).
-- name: EnableAuditPurge :exec
SELECT set_config('goanime.audit_purge', 'on', true);

-- name: PurgeAdminAudit :execrows
DELETE FROM admin_audit_log WHERE at < now() - make_interval(days => sqlc.arg(days)::int);

-- name: ReplacePosterKey :one
UPDATE anime SET poster_key = sqlc.arg(new_key)::text, updated_at = now()
WHERE poster_key = sqlc.arg(old_key)::text
RETURNING id, slug;

-- name: AdminListDemoAnime :many
SELECT id, slug, title, year, status
FROM anime WHERE slug LIKE 'demo-%' ORDER BY slug;
