-- L4, модерация (docs/adr/0036-moderation.md): комментарии к сериям, единая очередь жалоб,
-- санкции зрителей и апелляции. Модератор обрабатывает комментарии и санкции (CapModeration),
-- без редактора статей и без почты/приглашений зрителей. Решение владельца 2026-11-14.
-- +goose Up
CREATE TABLE episode_comments (
  id          bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  episode_id  bigint NOT NULL REFERENCES episodes (id) ON DELETE CASCADE,
  viewer_id   bigint REFERENCES viewer_users (id) ON DELETE SET NULL,
  parent_id   bigint REFERENCES episode_comments (id) ON DELETE SET NULL,
  body        text NOT NULL CHECK (char_length(body) BETWEEN 3 AND 2000),
  hidden_at   timestamptz,
  hidden_by   bigint REFERENCES admin_users (id) ON DELETE SET NULL,
  deleted_at  timestamptz,
  created_at  timestamptz NOT NULL DEFAULT now(),
  updated_at  timestamptz NOT NULL DEFAULT now(),
  edited_at   timestamptz,
  CONSTRAINT episode_comments_not_self_parent CHECK (parent_id IS NULL OR parent_id <> id)
);
CREATE INDEX episode_comments_episode_idx ON episode_comments (episode_id, id);
CREATE INDEX episode_comments_admin_idx ON episode_comments (id DESC);

CREATE TABLE comment_reports (
  id          bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  target_kind text NOT NULL CHECK (target_kind IN ('article_comment', 'episode_comment')),
  target_id   bigint NOT NULL CHECK (target_id > 0),
  reporter_id bigint REFERENCES viewer_users (id) ON DELETE SET NULL,
  reason      text NOT NULL CHECK (reason IN ('spam', 'abuse', 'spoiler', 'other')),
  details     text NOT NULL DEFAULT '' CHECK (char_length(details) <= 500),
  status      text NOT NULL DEFAULT 'open' CHECK (status IN ('open', 'resolved', 'rejected')),
  handled_by  bigint REFERENCES admin_users (id) ON DELETE SET NULL,
  handled_at  timestamptz,
  note        text NOT NULL DEFAULT '' CHECK (char_length(note) <= 2000),
  created_at  timestamptz NOT NULL DEFAULT now(),
  CONSTRAINT comment_reports_handled_chk CHECK (
    (status = 'open' AND handled_at IS NULL AND handled_by IS NULL) OR
    (status <> 'open' AND handled_at IS NOT NULL)
  )
);
CREATE INDEX comment_reports_queue_idx ON comment_reports (status, id DESC);
CREATE INDEX comment_reports_target_idx ON comment_reports (target_kind, target_id);
CREATE UNIQUE INDEX comment_reports_open_uniq ON comment_reports (reporter_id, target_kind, target_id)
  WHERE status = 'open' AND reporter_id IS NOT NULL;

CREATE TABLE viewer_sanctions (
  id            bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  viewer_id     bigint NOT NULL REFERENCES viewer_users (id) ON DELETE CASCADE,
  kind          text NOT NULL CHECK (kind IN ('login', 'comments', 'ratings')),
  reason        text NOT NULL CHECK (char_length(reason) BETWEEN 3 AND 2000),
  starts_at     timestamptz NOT NULL DEFAULT now(),
  ends_at       timestamptz,
  issued_by     bigint REFERENCES admin_users (id) ON DELETE SET NULL,
  revoked_at    timestamptz,
  revoked_by    bigint REFERENCES admin_users (id) ON DELETE SET NULL,
  revoke_reason text NOT NULL DEFAULT '' CHECK (char_length(revoke_reason) <= 2000),
  created_at    timestamptz NOT NULL DEFAULT now(),
  CONSTRAINT viewer_sanctions_ends_chk CHECK (ends_at IS NULL OR ends_at > starts_at),
  CONSTRAINT viewer_sanctions_revoke_chk CHECK (
    (revoked_at IS NULL AND revoked_by IS NULL) OR
    (revoked_at IS NOT NULL)
  )
);
CREATE INDEX viewer_sanctions_viewer_idx ON viewer_sanctions (viewer_id, id DESC);
CREATE INDEX viewer_sanctions_active_idx ON viewer_sanctions (viewer_id, kind)
  WHERE revoked_at IS NULL;

CREATE TABLE sanction_appeals (
  id          bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  sanction_id bigint NOT NULL REFERENCES viewer_sanctions (id) ON DELETE CASCADE,
  viewer_id   bigint NOT NULL REFERENCES viewer_users (id) ON DELETE CASCADE,
  body        text NOT NULL CHECK (char_length(body) BETWEEN 3 AND 2000),
  status      text NOT NULL DEFAULT 'open' CHECK (status IN ('open', 'approved', 'rejected')),
  decided_by  bigint REFERENCES admin_users (id) ON DELETE SET NULL,
  decided_at  timestamptz,
  note        text NOT NULL DEFAULT '' CHECK (char_length(note) <= 2000),
  created_at  timestamptz NOT NULL DEFAULT now(),
  CONSTRAINT sanction_appeals_one_per_sanction UNIQUE (sanction_id),
  CONSTRAINT sanction_appeals_decided_chk CHECK (
    (status = 'open' AND decided_at IS NULL AND decided_by IS NULL) OR
    (status <> 'open' AND decided_at IS NOT NULL)
  )
);
CREATE INDEX sanction_appeals_queue_idx ON sanction_appeals (status, id DESC);

-- Перенос уже поданных жалоб на комментарии к статьям (одна жалоба на комментарий, причина other).
INSERT INTO comment_reports (target_kind, target_id, reporter_id, reason, status, created_at)
SELECT 'article_comment', c.id, c.reported_by, 'other', 'open', c.reported_at
FROM article_comments c
WHERE c.reported_at IS NOT NULL;

REVOKE ALL ON episode_comments, comment_reports, viewer_sanctions, sanction_appeals FROM PUBLIC;
GRANT SELECT, INSERT ON episode_comments TO goanime_app;
GRANT UPDATE (body, hidden_at, hidden_by, deleted_at, updated_at, edited_at) ON episode_comments TO goanime_app;
GRANT SELECT, INSERT ON comment_reports TO goanime_app;
GRANT UPDATE (status, handled_by, handled_at, note) ON comment_reports TO goanime_app;
GRANT SELECT, INSERT ON viewer_sanctions TO goanime_app;
GRANT UPDATE (revoked_at, revoked_by, revoke_reason) ON viewer_sanctions TO goanime_app;
GRANT SELECT, INSERT ON sanction_appeals TO goanime_app;
GRANT UPDATE (status, decided_by, decided_at, note) ON sanction_appeals TO goanime_app;

-- +goose Down
DROP TABLE sanction_appeals;
DROP TABLE viewer_sanctions;
DROP TABLE comment_reports;
DROP TABLE episode_comments;
