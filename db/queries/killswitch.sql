-- Выключатели в БД (миграция 00024, ADR 0028). CLI (роль мигратора): bin/admin publication.

-- name: GetKillSwitch :one
SELECT enabled, changed_at, changed_by FROM kill_switches WHERE name = $1;

-- name: SetKillSwitch :execrows
-- CLI: переключение; журнал пишет триггер kill_switches_audit (автор — goanime.actor этой транзакции).
UPDATE kill_switches SET enabled = sqlc.arg(enabled)::boolean WHERE name = sqlc.arg(name) AND enabled IS DISTINCT FROM sqlc.arg(enabled)::boolean;

-- name: SetAuditActor :exec
-- CLI: автор для журнала, который пишут триггеры (только до конца транзакции).
SELECT set_config('goanime.actor', sqlc.arg(actor)::text, true);
