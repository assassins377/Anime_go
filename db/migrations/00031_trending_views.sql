-- L4, автоматический «В тренде» (docs/adr/0040-trending-auto.md): уникальные просмотры
-- за календарные сутки UTC (хеш зрителя, без IP) и суточный агрегат для главной.
-- +goose Up
CREATE TABLE anime_view_events (
    anime_id     bigint NOT NULL REFERENCES anime (id) ON DELETE CASCADE,
    viewed_on    date   NOT NULL,
    viewer_hash  bytea  NOT NULL CHECK (octet_length(viewer_hash) = 32),
    recorded_at  timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (anime_id, viewed_on, viewer_hash)
);

CREATE INDEX anime_view_events_on_idx ON anime_view_events (viewed_on);

CREATE TABLE anime_view_daily (
    anime_id bigint NOT NULL REFERENCES anime (id) ON DELETE CASCADE,
    day      date   NOT NULL,
    views    integer NOT NULL CHECK (views >= 0),
    PRIMARY KEY (anime_id, day)
);

CREATE INDEX anime_view_daily_day_idx ON anime_view_daily (day);

GRANT SELECT, INSERT, DELETE ON anime_view_events TO goanime_app;
GRANT SELECT, INSERT, DELETE ON anime_view_daily TO goanime_app;
-- UPSERT агрегата делает UPDATE views.
GRANT UPDATE (views) ON anime_view_daily TO goanime_app;

-- +goose Down
REVOKE UPDATE (views) ON anime_view_daily FROM goanime_app;
REVOKE SELECT, INSERT, DELETE ON anime_view_events FROM goanime_app;
REVOKE SELECT, INSERT, DELETE ON anime_view_daily FROM goanime_app;
DROP TABLE IF EXISTS anime_view_daily;
DROP TABLE IF EXISTS anime_view_events;
