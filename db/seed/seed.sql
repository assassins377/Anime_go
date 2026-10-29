-- Seed L0: вымышленные тайтлы и студии, совпадения с реальными произведениями случайны.
-- Идемпотентен: перезаливает каталог целиком. Только для разработки.
BEGIN;
TRUNCATE episodes, anime_genres, anime_studios, anime, genres, studios RESTART IDENTITY;

INSERT INTO genres (slug, name) VALUES
 ('romance','Романтика'),('comedy','Комедия'),('drama','Драма'),('fantasy','Фэнтези'),
 ('school','Школа'),('slice-of-life','Повседневность'),('sci-fi','Фантастика'),('mystery','Детектив');

INSERT INTO studios (slug, name) VALUES
 ('lunar-ink','Lunar Ink'),('paper-crane','Paper Crane Works'),('neon-moth','Neon Moth'),('quiet-harbor','Quiet Harbor');

INSERT INTO anime (slug, title, synopsis, kind, year, age_rating, status, featured_rank, published_at, created_at) VALUES
 ('lantern-after-rain','Фонарь после дождя','Вымышленный сюжет для разработки.','tv',2021,'18+','published',1,now()-interval '30 day',now()-interval '30 day'),
 ('velvet-observatory','Бархатная обсерватория','Вымышленный сюжет для разработки.','tv',2022,'18+','published',2,now()-interval '29 day',now()-interval '29 day'),
 ('salt-and-honey','Соль и мёд','Вымышленный сюжет для разработки.','ova',2019,'18+','published',3,now()-interval '28 day',now()-interval '28 day'),
 ('midnight-tram-line','Полуночный трамвай','Вымышленный сюжет для разработки.','tv',2023,'18+','published',NULL,now()-interval '27 day',now()-interval '27 day'),
 ('glass-fox-diaries','Дневники стеклянной лисы','Вымышленный сюжет для разработки.','ona',2024,'18+','published',4,now()-interval '26 day',now()-interval '26 day'),
 ('summer-of-paper-kites','Лето бумажных змеев','Вымышленный сюжет для разработки.','movie',2020,'16+','published',NULL,now()-interval '25 day',now()-interval '25 day'),
 ('crimson-library','Багровая библиотека','Вымышленный сюжет для разработки.','tv',2018,'18+','published',NULL,now()-interval '24 day',now()-interval '24 day'),
 ('orbit-of-two','Орбита на двоих','Вымышленный сюжет для разработки.','tv',2025,'18+','published',5,now()-interval '23 day',now()-interval '23 day'),
 ('tea-house-secrets','Тайны чайного дома','Вымышленный сюжет для разработки.','ova',2017,'18+','published',NULL,now()-interval '22 day',now()-interval '22 day'),
 ('silver-thread','Серебряная нить','Вымышленный сюжет для разработки.','ona',2023,'18+','published',NULL,now()-interval '21 day',now()-interval '21 day'),
 ('clockwork-garden','Заводной сад','Вымышленный сюжет для разработки.','movie',2022,'16+','published',NULL,now()-interval '20 day',now()-interval '20 day'),
 ('north-wind-dormitory','Общежитие северного ветра','Вымышленный сюжет для разработки.','tv',2024,'18+','published',NULL,now()-interval '19 day',now()-interval '19 day'),
 ('violet-signal','Фиолетовый сигнал','Вымышленный сюжет для разработки.','tv',2025,'18+','published',NULL,now()-interval '18 day',now()-interval '18 day'),
 ('harbor-lights-ova','Огни гавани','Вымышленный сюжет для разработки.','ova',2021,'18+','published',NULL,now()-interval '17 day',now()-interval '17 day'),
 ('moonlit-atelier','Лунное ателье','Вымышленный сюжет для разработки.','tv',2026,'18+','published',NULL,now()-interval '16 day',now()-interval '16 day'),
 ('static-hearts','Статичные сердца','Вымышленный сюжет для разработки.','ona',2026,'18+','published',NULL,now()-interval '15 day',now()-interval '15 day'),
 ('draft-unreleased-one','Черновик: не опубликован','Скрытая запись для проверки 404.','tv',2026,'18+','draft',NULL,NULL,now()-interval '1 day'),
 ('draft-unreleased-two','Черновик: второй','Скрытая запись для проверки 404.','ova',2026,'18+','draft',NULL,NULL,now());

INSERT INTO anime_genres (anime_id, genre_id)
SELECT a.id, g.id FROM anime a JOIN genres g ON g.id IN (1 + a.id % 8, 1 + (a.id * 3) % 8) ON CONFLICT DO NOTHING;
INSERT INTO anime_studios (anime_id, studio_id) SELECT a.id, 1 + a.id % 4 FROM anime a;

-- По 3–12 эпизодов; у части опубликованных тайтлов последний эпизод — черновик.
INSERT INTO episodes (anime_id, number, title, status, published_at)
SELECT a.id, n, 'Эпизод ' || n,
       CASE WHEN a.status = 'published' AND n < 3 + a.id % 10 THEN 'published'::content_status ELSE 'draft' END,
       CASE WHEN a.status = 'published' AND n < 3 + a.id % 10 THEN a.published_at + n * interval '1 day' END
FROM anime a, generate_series(1, 3 + a.id % 10) AS n;
COMMIT;
