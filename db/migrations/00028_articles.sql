-- L4, раздел «Статьи» (docs/adr/0034-articles.md): редакционные статьи, правки, комментарии, лайки и закладки.
-- Публично видны только status=published и published_at <= now() (расписание без cron).
-- Пишет только Admin (права маршрутов); рантайм не удаляет статьи (архив) и правки (только INSERT).
-- +goose Up
CREATE TABLE articles (
  id           bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  slug         text NOT NULL UNIQUE CHECK (slug ~ '^[a-z0-9]+(-[a-z0-9]+)*$' AND length(slug) BETWEEN 1 AND 128),
  title        text NOT NULL CHECK (char_length(title) BETWEEN 3 AND 200),
  lead         text NOT NULL DEFAULT '' CHECK (char_length(lead) <= 500),
  body         text NOT NULL CHECK (char_length(body) BETWEEN 10 AND 100000),
  anime_id     bigint REFERENCES anime (id) ON DELETE SET NULL,
  status       text NOT NULL DEFAULT 'draft' CHECK (status IN ('draft', 'published', 'archived')),
  published_at timestamptz,
  created_by   bigint REFERENCES admin_users (id) ON DELETE SET NULL,
  created_at   timestamptz NOT NULL DEFAULT now(),
  updated_at   timestamptz NOT NULL DEFAULT now(),
  CONSTRAINT articles_published_at_chk CHECK (status <> 'published' OR published_at IS NOT NULL)
);
CREATE INDEX articles_public_idx ON articles (published_at DESC, id DESC)
  WHERE status = 'published';
CREATE INDEX articles_anime_idx ON articles (anime_id) WHERE anime_id IS NOT NULL;
CREATE INDEX articles_status_idx ON articles (status, id DESC);

CREATE TABLE article_revisions (
  id           bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  article_id   bigint NOT NULL REFERENCES articles (id) ON DELETE CASCADE,
  action       text NOT NULL CHECK (action IN ('create', 'save', 'publish', 'schedule', 'archive', 'draft', 'restore')),
  slug         text NOT NULL,
  title        text NOT NULL,
  lead         text NOT NULL,
  body         text NOT NULL,
  anime_id     bigint,
  status       text NOT NULL,
  published_at timestamptz,
  actor_id     bigint REFERENCES admin_users (id) ON DELETE SET NULL,
  actor        text NOT NULL CHECK (char_length(actor) BETWEEN 1 AND 64),
  created_at   timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX article_revisions_article_idx ON article_revisions (article_id, id DESC);

CREATE TABLE article_comments (
  id          bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  article_id  bigint NOT NULL REFERENCES articles (id) ON DELETE CASCADE,
  viewer_id   bigint REFERENCES viewer_users (id) ON DELETE SET NULL,
  parent_id   bigint REFERENCES article_comments (id) ON DELETE SET NULL,
  body        text NOT NULL CHECK (char_length(body) BETWEEN 3 AND 2000),
  hidden_at   timestamptz,
  hidden_by   bigint REFERENCES admin_users (id) ON DELETE SET NULL,
  deleted_at  timestamptz,
  reported_at timestamptz,
  reported_by bigint REFERENCES viewer_users (id) ON DELETE SET NULL,
  created_at  timestamptz NOT NULL DEFAULT now(),
  updated_at  timestamptz NOT NULL DEFAULT now(),
  edited_at   timestamptz,
  CONSTRAINT article_comments_not_self_parent CHECK (parent_id IS NULL OR parent_id <> id)
);
CREATE INDEX article_comments_article_idx ON article_comments (article_id, id);
CREATE INDEX article_comments_admin_idx ON article_comments (id DESC);

CREATE TABLE article_likes (
  article_id bigint NOT NULL REFERENCES articles (id) ON DELETE CASCADE,
  user_id    bigint NOT NULL REFERENCES viewer_users (id) ON DELETE CASCADE,
  created_at timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY (article_id, user_id)
);
CREATE INDEX article_likes_user_idx ON article_likes (user_id, created_at DESC);

CREATE TABLE article_bookmarks (
  article_id bigint NOT NULL REFERENCES articles (id) ON DELETE CASCADE,
  user_id    bigint NOT NULL REFERENCES viewer_users (id) ON DELETE CASCADE,
  created_at timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY (article_id, user_id)
);
CREATE INDEX article_bookmarks_user_idx ON article_bookmarks (user_id, created_at DESC);

REVOKE ALL ON articles, article_revisions, article_comments, article_likes, article_bookmarks FROM PUBLIC;
GRANT SELECT, INSERT ON articles TO goanime_app;
GRANT UPDATE (slug, title, lead, body, anime_id, status, published_at, updated_at) ON articles TO goanime_app;
GRANT SELECT, INSERT ON article_revisions TO goanime_app;
GRANT SELECT, INSERT ON article_comments TO goanime_app;
GRANT UPDATE (body, hidden_at, hidden_by, deleted_at, reported_at, reported_by, updated_at, edited_at) ON article_comments TO goanime_app;
GRANT SELECT, INSERT, DELETE ON article_likes TO goanime_app;
GRANT SELECT, INSERT, DELETE ON article_bookmarks TO goanime_app;

-- +goose Down
DROP TABLE article_bookmarks;
DROP TABLE article_likes;
DROP TABLE article_comments;
DROP TABLE article_revisions;
DROP TABLE articles;
