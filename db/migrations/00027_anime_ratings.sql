-- L3 (перенесено из L4, решение владельца 2026-11-11), флаг ratings: оценки тайтлов зрителями (docs/adr/0031-anime-ratings.md).
-- Одна строка на зрителя и тайтл (PRIMARY KEY — защита от гонок: повторная оценка — UPSERT одной строки).
-- Шкала 1–5 звёзд (решение владельца 2026-11-11, матрица 1.3). Средняя и число оценок считаются из строк,
-- без счётчиков в anime: нечему расходиться при параллельных запросах.
-- Удаление учётки или тайтла удаляет оценки (ON DELETE CASCADE). Рантайм меняет только score/updated_at
-- своей строки и удаляет свою строку («Снять оценку»); user_id и anime_id не переписываются.
-- +goose Up
CREATE TABLE anime_ratings (
  user_id    bigint   NOT NULL REFERENCES viewer_users (id) ON DELETE CASCADE,
  anime_id   bigint   NOT NULL REFERENCES anime (id) ON DELETE CASCADE,
  score      smallint NOT NULL CHECK (score BETWEEN 1 AND 5),
  created_at timestamptz NOT NULL DEFAULT now(),
  updated_at timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY (user_id, anime_id)
);
-- Средняя по тайтлу и пакет для карточек: по anime_id без чтения кучи (score, user_id в индексе).
CREATE INDEX anime_ratings_anime_idx ON anime_ratings (anime_id) INCLUDE (score, user_id);

GRANT SELECT, INSERT, DELETE ON anime_ratings TO goanime_app;
GRANT UPDATE (score, updated_at) ON anime_ratings TO goanime_app;

-- +goose Down
DROP TABLE anime_ratings;
