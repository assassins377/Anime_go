-- +goose Up
-- Каталог L0/L1: аниме, жанры, студии, связи, эпизоды.
CREATE TYPE content_status AS ENUM ('draft', 'published');
CREATE TYPE anime_kind AS ENUM ('tv', 'movie', 'ova', 'ona');

CREATE TABLE genres (
    id         bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    slug       text NOT NULL UNIQUE CHECK (slug ~ '^[a-z0-9]+(-[a-z0-9]+)*$' AND length(slug) <= 64),
    name       text NOT NULL CHECK (length(name) BETWEEN 1 AND 64),
    created_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE studios (
    id         bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    slug       text NOT NULL UNIQUE CHECK (slug ~ '^[a-z0-9]+(-[a-z0-9]+)*$' AND length(slug) <= 64),
    name       text NOT NULL CHECK (length(name) BETWEEN 1 AND 128),
    created_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE anime (
    id            bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    slug          text NOT NULL UNIQUE CHECK (slug ~ '^[a-z0-9]+(-[a-z0-9]+)*$' AND length(slug) <= 128),
    title         text NOT NULL CHECK (length(title) BETWEEN 1 AND 256),
    synopsis      text NOT NULL DEFAULT '' CHECK (length(synopsis) <= 5000),
    kind          anime_kind NOT NULL,
    year          smallint NOT NULL CHECK (year BETWEEN 1950 AND 2100),
    age_rating    text NOT NULL DEFAULT '18+' CHECK (age_rating IN ('16+', '18+')),
    status        content_status NOT NULL DEFAULT 'draft',
    featured_rank smallint CHECK (featured_rank BETWEEN 1 AND 100), -- ручная «Подборка» (матрица 1.3)
    published_at  timestamptz,
    created_at    timestamptz NOT NULL DEFAULT now(),
    updated_at    timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT anime_published_at_chk CHECK ((status = 'published') = (published_at IS NOT NULL))
);
CREATE INDEX anime_pub_created_idx ON anime (created_at DESC, id DESC) WHERE status = 'published';
CREATE INDEX anime_pub_year_idx    ON anime (year, id) WHERE status = 'published';
CREATE INDEX anime_pub_kind_idx    ON anime (kind, id) WHERE status = 'published';
CREATE UNIQUE INDEX anime_featured_rank_uq ON anime (featured_rank) WHERE featured_rank IS NOT NULL;

CREATE TABLE anime_genres (
    anime_id bigint NOT NULL REFERENCES anime (id) ON DELETE CASCADE,
    genre_id bigint NOT NULL REFERENCES genres (id) ON DELETE RESTRICT,
    PRIMARY KEY (anime_id, genre_id)
);
CREATE INDEX anime_genres_genre_idx ON anime_genres (genre_id, anime_id);

CREATE TABLE anime_studios (
    anime_id  bigint NOT NULL REFERENCES anime (id) ON DELETE CASCADE,
    studio_id bigint NOT NULL REFERENCES studios (id) ON DELETE RESTRICT,
    PRIMARY KEY (anime_id, studio_id)
);
CREATE INDEX anime_studios_studio_idx ON anime_studios (studio_id, anime_id);

-- Эпизоды: только метаданные, видео в L1 не выдаётся (ADR 0002, playback.md).
CREATE TABLE episodes (
    id           bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    anime_id     bigint NOT NULL REFERENCES anime (id) ON DELETE CASCADE,
    number       integer NOT NULL CHECK (number BETWEEN 1 AND 10000),
    title        text NOT NULL DEFAULT '' CHECK (length(title) <= 256),
    status       content_status NOT NULL DEFAULT 'draft',
    published_at timestamptz,
    created_at   timestamptz NOT NULL DEFAULT now(),
    updated_at   timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT episodes_anime_number_uq UNIQUE (anime_id, number),
    CONSTRAINT episodes_published_at_chk CHECK ((status = 'published') = (published_at IS NOT NULL))
);
CREATE INDEX episodes_pub_latest_idx ON episodes (published_at DESC, id DESC) WHERE status = 'published';

-- +goose Down
DROP TABLE IF EXISTS episodes;
DROP TABLE IF EXISTS anime_studios;
DROP TABLE IF EXISTS anime_genres;
DROP TABLE IF EXISTS anime;
DROP TABLE IF EXISTS studios;
DROP TABLE IF EXISTS genres;
DROP TYPE IF EXISTS anime_kind;
DROP TYPE IF EXISTS content_status;
