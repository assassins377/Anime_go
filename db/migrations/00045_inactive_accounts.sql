-- +goose Up
-- Удаление неактивных аккаунтов зрителей (ADR 0086, решение владельца 2026-12-04).
-- last_active_at — момент последней активности: создание сессии (любой успешный вход) или
-- обновление last_seen_at сессии (Session() не чаще раза в минуту). Ставит триггер на
-- viewer_sessions, поэтому учтены все пути входа (пароль, ключ доступа, ссылки из писем).
-- inactive_warned_at — момент, когда письмо-предупреждение действительно отправлено; активность
-- его сбрасывает. Удаляет только bin/admin retention-purge (роль-мигратор), не раньше чем через
-- срок предупреждения после отправки. Персонал (admin_users) — отдельная таблица, не затрагивается.
ALTER TABLE viewer_users
  ADD COLUMN last_active_at timestamptz,
  ADD COLUMN inactive_warned_at timestamptz;

-- Заполнение по тому, что уже известно: регистрация, смена пароля, подтверждение адреса,
-- последняя активность сессий, последнее сохранение прогресса просмотра.
UPDATE viewer_users u SET last_active_at = GREATEST(
  u.created_at, u.password_changed_at, coalesce(u.email_confirmed_at, u.created_at),
  coalesce((SELECT max(s.last_seen_at) FROM viewer_sessions s WHERE s.user_id = u.id), u.created_at),
  coalesce((SELECT max(p.updated_at) FROM viewer_watch_progress p WHERE p.user_id = u.id), u.created_at));

ALTER TABLE viewer_users
  ALTER COLUMN last_active_at SET DEFAULT now(),
  ALTER COLUMN last_active_at SET NOT NULL;
CREATE INDEX viewer_users_last_active_idx ON viewer_users (last_active_at);

-- Очередь писем-предупреждений. active_at — last_active_at на момент постановки (цикл неактивности):
-- UNIQUE (viewer_id, active_at) — одно письмо на цикл, повторно не ставится и не шлётся.
CREATE TABLE inactive_account_warnings (
  id           bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  viewer_id    bigint NOT NULL REFERENCES viewer_users (id) ON DELETE CASCADE,
  active_at    timestamptz NOT NULL,
  warning_days integer NOT NULL CHECK (warning_days BETWEEN 7 AND 3650),
  state        text NOT NULL DEFAULT 'queued'
               CHECK (state IN ('queued', 'sending', 'sent', 'failed', 'cancelled')),
  attempts     integer NOT NULL DEFAULT 0 CHECK (attempts >= 0),
  run_after    timestamptz NOT NULL DEFAULT now(),
  last_error   text CHECK (last_error IS NULL OR char_length(last_error) <= 500),
  sent_at      timestamptz,
  created_at   timestamptz NOT NULL DEFAULT now(),
  updated_at   timestamptz NOT NULL DEFAULT now(),
  UNIQUE (viewer_id, active_at)
);
CREATE INDEX inactive_account_warnings_ready_idx
  ON inactive_account_warnings (run_after, id) WHERE state IN ('queued', 'sending');

-- +goose StatementBegin
CREATE FUNCTION viewer_sessions_activity() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
  -- Не чаще раза в час на учётку (меньше записей), но предупреждение сбрасывается сразу.
  UPDATE viewer_users SET last_active_at = now(), inactive_warned_at = NULL
  WHERE id = NEW.user_id
    AND (last_active_at < now() - interval '1 hour' OR inactive_warned_at IS NOT NULL);
  RETURN NULL;
END $$;
-- +goose StatementEnd
CREATE TRIGGER viewer_sessions_activity
  AFTER INSERT OR UPDATE OF last_seen_at ON viewer_sessions
  FOR EACH ROW EXECUTE FUNCTION viewer_sessions_activity();

REVOKE ALL ON inactive_account_warnings FROM PUBLIC;
-- Рантайм (воркер писем в goanime) только читает и обновляет состояние; ставит и удаляет bin/admin.
GRANT SELECT ON inactive_account_warnings TO goanime_app;
GRANT UPDATE (state, attempts, run_after, last_error, sent_at, updated_at) ON inactive_account_warnings TO goanime_app;
GRANT UPDATE (last_active_at, inactive_warned_at) ON viewer_users TO goanime_app;

-- +goose Down
DROP TRIGGER IF EXISTS viewer_sessions_activity ON viewer_sessions;
DROP FUNCTION IF EXISTS viewer_sessions_activity();
REVOKE UPDATE (last_active_at, inactive_warned_at) ON viewer_users FROM goanime_app;
DROP TABLE IF EXISTS inactive_account_warnings;
DROP INDEX IF EXISTS viewer_users_last_active_idx;
ALTER TABLE viewer_users DROP COLUMN IF EXISTS inactive_warned_at, DROP COLUMN IF EXISTS last_active_at;
