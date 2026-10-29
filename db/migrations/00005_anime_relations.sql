-- +goose Up
-- Связанные тайтлы: направленная связь «anime_id → related_id» с видом (related — сиквел/приквел/… для anime_id).
CREATE TYPE relation_kind AS ENUM ('sequel', 'prequel', 'side_story', 'spin_off', 'movie', 'alternative', 'other');
CREATE TABLE anime_relations (
    anime_id   bigint NOT NULL REFERENCES anime (id) ON DELETE CASCADE,
    related_id bigint NOT NULL REFERENCES anime (id) ON DELETE CASCADE,
    kind       relation_kind NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (anime_id, related_id),
    CONSTRAINT anime_relations_no_self CHECK (anime_id <> related_id)
);
CREATE INDEX anime_relations_related_idx ON anime_relations (related_id);

-- +goose Down
DROP TABLE IF EXISTS anime_relations;
DROP TYPE IF EXISTS relation_kind;
