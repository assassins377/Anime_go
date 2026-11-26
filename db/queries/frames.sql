-- name: ListAnimeFrames :many
SELECT id, anime_id, position, key, alt, created_at
FROM anime_frames
WHERE anime_id = $1
ORDER BY position;

-- name: GetAnimeFrame :one
SELECT id, anime_id, position, key, alt, created_at
FROM anime_frames
WHERE id = $1 AND anime_id = $2;

-- name: CountAnimeFrames :one
SELECT count(*)::int AS n
FROM anime_frames
WHERE anime_id = $1;

-- name: NextFramePosition :one
SELECT COALESCE(MAX(position), 0)::smallint AS pos
FROM anime_frames
WHERE anime_id = $1;

-- name: InsertAnimeFrame :one
INSERT INTO anime_frames (anime_id, position, key, alt)
VALUES ($1, $2, $3, $4)
RETURNING id, anime_id, position, key, alt, created_at;

-- name: UpdateFramePosition :exec
UPDATE anime_frames SET position = $2 WHERE id = $1 AND anime_id = $3;

-- name: DeleteAnimeFrame :one
DELETE FROM anime_frames
WHERE id = $1 AND anime_id = $2
RETURNING key;

-- name: ListFrameKeysForAnime :many
SELECT key FROM anime_frames WHERE anime_id = $1;

-- name: AnimeFramesPublicOK :one
SELECT anime_frames_public_ok($1)::bool AS ok;

-- name: AnimeIDByFrameKey :one
SELECT a.id, a.slug, a.status
FROM anime_frames f
JOIN anime a ON a.id = f.anime_id
WHERE f.key = $1;
