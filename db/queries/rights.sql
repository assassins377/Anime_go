-- Права на материал (ADR 0015). Рантайм (goanime_app), изменения — только вместе с записью журнала.

-- name: AdminListRights :many
SELECT r.id, r.anime_id, r.episode_id, e.number AS episode_number, r.basis, r.holder, r.contract_ref, r.territories, r.uses,
       r.valid_from, r.valid_until, r.state, r.note, r.state_reason, r.created_at, r.updated_at,
       (r.state = 'approved' AND r.valid_until IS NOT NULL AND r.valid_until < current_date)::bool AS expired,
       (r.state = 'approved' AND r.valid_from > current_date)::bool AS not_yet
FROM content_rights r LEFT JOIN episodes e ON e.id = r.episode_id
WHERE r.anime_id = $1
ORDER BY r.id DESC
LIMIT 200;

-- name: AdminCreateRights :one
INSERT INTO content_rights (anime_id, episode_id, basis, holder, contract_ref, territories, uses, valid_from, valid_until, state, note, created_by)
VALUES (sqlc.arg(anime_id), sqlc.narg(episode_id), sqlc.arg(basis), sqlc.arg(holder), sqlc.arg(contract_ref), sqlc.arg(territories),
        sqlc.arg(uses), sqlc.arg(valid_from), sqlc.narg(valid_until), sqlc.arg(state), sqlc.arg(note), sqlc.narg(created_by))
RETURNING id;

-- Блокировка строки: параллельные смены состояния не теряются.
-- name: AdminGetRights :one
SELECT id, anime_id, episode_id, state FROM content_rights WHERE id = $1 FOR UPDATE;

-- name: AdminSetRightsState :execrows
UPDATE content_rights SET state = sqlc.arg(state), state_reason = sqlc.arg(reason), updated_at = now()
WHERE id = sqlc.arg(id) AND state = sqlc.arg(from_state);

-- name: EpisodeRightsOK :one
SELECT episode_rights_ok($1)::bool AS ok;
