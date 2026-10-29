-- Seed для разработки и тестового сервера: известные аниме для наглядности.
-- Только фактические метаданные (названия, год, число серий, студия, жанры); описания написаны заново,
-- обложки — SVG-заглушки, видео нет. Идемпотентен: перезаливает каталог целиком.
BEGIN;
TRUNCATE episodes, anime_genres, anime_studios, anime, genres, studios RESTART IDENTITY;

INSERT INTO genres (slug, name) VALUES
 ('action','Экшен'),('adventure','Приключения'),('comedy','Комедия'),('drama','Драма'),('fantasy','Фэнтези'),
 ('mystery','Детектив'),('romance','Романтика'),('school','Школа'),('sci-fi','Фантастика'),
 ('slice-of-life','Повседневность'),('sports','Спорт'),('thriller','Триллер');

INSERT INTO studios (slug, name) VALUES
 ('bones','Bones'),('white-fox','White Fox'),('sunrise','Sunrise'),('madhouse','Madhouse'),('wit-studio','Wit Studio'),
 ('cloverworks','CloverWorks'),('comix-wave-films','CoMix Wave Films'),('studio-ghibli','Studio Ghibli'),
 ('kyoto-animation','Kyoto Animation'),('gainax','Gainax'),('tatsunoko','Tatsunoko Production'),('ufotable','ufotable'),
 ('mappa','MAPPA'),('production-ig','Production I.G'),('a-1-pictures','A-1 Pictures'),('kinema-citrus','Kinema Citrus'),
 ('trigger','Trigger'),('science-saru','Science SARU'),('artland','Artland'),('satelight','Satelight');

-- n — порядок добавления (1 — самый старый), eps — число серий, studios/genres — слаги через запятую.
CREATE TEMP TABLE seed_anime (n int, slug text, title text, synopsis text, kind anime_kind, year int, age text,
  featured int, eps int, studios text, genres text, status content_status) ON COMMIT DROP;
INSERT INTO seed_anime VALUES
 (1,'fullmetal-alchemist-brotherhood','Стальной алхимик: Братство','Fullmetal Alchemist: Brotherhood. Два брата-алхимика платят страшную цену за попытку вернуть мать и отправляются искать философский камень, а находят заговор, охвативший всю страну.','tv',2009,'16+',1,64,'bones','action,adventure,fantasy,drama','published'),
 (2,'steins-gate','Врата Штейна','Steins;Gate. Чудаковатый изобретатель из Акихабары случайно собирает машину, отправляющую сообщения в прошлое, и быстро понимает, что каждое изменение имеет свою цену.','tv',2011,'16+',3,24,'white-fox','sci-fi,thriller,drama','published'),
 (3,'cowboy-bebop','Ковбой Бибоп','Cowboy Bebop. Команда охотников за головами на потрёпанном корабле летает по колонизированной Солнечной системе, гоняясь за наградами и собственным прошлым.','tv',1998,'16+',4,26,'sunrise','sci-fi,action,drama','published'),
 (4,'death-note','Тетрадь смерти','Death Note. Отличник находит тетрадь, способную убить любого, чьё имя в неё записано, и решает переделать мир. По его следу идёт загадочный детектив.','tv',2006,'16+',NULL,37,'madhouse','mystery,thriller','published'),
 (5,'neon-genesis-evangelion','Евангелион','Neon Genesis Evangelion. Подростка вызывают в секретную организацию пилотировать гигантского робота против таинственных Ангелов — и разбираться с собственными страхами.','tv',1995,'16+',NULL,26,'gainax,tatsunoko','sci-fi,action,drama','published'),
 (6,'spirited-away','Унесённые призраками','Sen to Chihiro no Kamikakushi. Девочка попадает в мир духов, где её родители превращены в свиней, и устраивается работать в волшебную купальню, чтобы их спасти.','movie',2001,'16+',NULL,1,'studio-ghibli','fantasy,adventure','published'),
 (7,'mushishi','Мушиси','Mushishi. Странствующий знаток муси — простейших форм жизни — путешествует по сельской Японии и помогает людям, столкнувшимся с необъяснимым.','tv',2005,'16+',NULL,26,'artland','slice-of-life,fantasy,mystery','published'),
 (8,'hellsing-ultimate','Хеллсинг: Война с нечистью','Hellsing Ultimate. Британская тайная организация охотится на вампиров с помощью самого опасного из них. Мрачная и очень жестокая экранизация манги.','ova',2006,'18+',NULL,10,'satelight,madhouse','action,fantasy,thriller','published'),
 (9,'hunter-x-hunter-2011','Охотник х Охотник','Hunter x Hunter. Мальчик с острова отправляется сдавать экзамен на охотника, чтобы найти пропавшего отца, и попадает в мир опасных испытаний и верной дружбы.','tv',2011,'16+',NULL,148,'madhouse','action,adventure,fantasy','published'),
 (10,'attack-on-titan','Атака титанов','Shingeki no Kyojin. Человечество живёт за огромными стенами, спасаясь от людоедов-титанов. Когда стена рушится, юноша клянётся уничтожить их всех.','tv',2013,'18+',5,25,'wit-studio','action,drama,fantasy','published'),
 (11,'one-punch-man','Ванпанчмен','One Punch Man. Герой-любитель стал настолько сильным, что побеждает любого врага с одного удара, и теперь страдает от скуки и бюрократии ассоциации героев.','tv',2015,'16+',NULL,12,'madhouse','action,comedy','published'),
 (12,'mob-psycho-100','Моб Психо 100','Mob Psycho 100. Скромный школьник с огромной экстрасенсорной силой подрабатывает у шарлатана-медиума и изо всех сил старается сдерживать эмоции.','tv',2016,'16+',NULL,12,'bones','action,comedy,school','published'),
 (13,'your-name','Твоё имя','Kimi no Na wa. Школьница из провинции и токийский парень необъяснимо меняются телами во сне и пытаются найти друг друга наяву.','movie',2016,'16+',NULL,1,'comix-wave-films','romance,drama,fantasy','published'),
 (14,'a-silent-voice','Форма голоса','Koe no Katachi. Бывший школьный задира пытается загладить вину перед глухой одноклассницей, которую когда-то довёл до перевода в другую школу.','movie',2016,'16+',NULL,1,'kyoto-animation','drama,romance,school','published'),
 (15,'made-in-abyss','Созданный в Бездне','Made in Abyss. Девочка-сирота и мальчик-робот спускаются в бездонную пропасть, полную чудес и смертельных опасностей, чтобы найти её мать.','tv',2017,'18+',NULL,13,'kinema-citrus','adventure,fantasy,drama','published'),
 (16,'violet-evergarden','Вайолет Эвергарден','Violet Evergarden. Бывшая девочка-солдат становится составительницей писем и, помогая другим выразить чувства, учится понимать свои.','tv',2018,'16+',NULL,13,'kyoto-animation','drama,fantasy','published'),
 (17,'devilman-crybaby','Девилмен: Плакса','Devilman Crybaby. Добрый подросток сливается с демоном, чтобы защищать людей, а мир вокруг стремительно погружается в паранойю и насилие.','ona',2018,'18+',NULL,10,'science-saru','action,drama,fantasy','published'),
 (18,'haikyuu','Волейбол!!','Haikyuu!!. Невысокий, но прыгучий школьник вступает в волейбольный клуб и вместе с бывшим соперником учится играть в команде.','tv',2014,'16+',NULL,25,'production-ig','sports,comedy,school','published'),
 (19,'kaguya-sama','Госпожа Кагуя: в любви как на войне','Kaguya-sama wa Kokurasetai. Президент и вице-президент школьного совета влюблены друг в друга, но гордость не позволяет признаться первым.','tv',2019,'16+',NULL,12,'a-1-pictures','romance,comedy,school','published'),
 (20,'demon-slayer','Клинок, рассекающий демонов','Kimetsu no Yaiba. Юноша вступает в корпус истребителей демонов, чтобы вернуть человеческий облик сестре, превращённой в демона.','tv',2019,'16+',NULL,26,'ufotable','action,fantasy','published'),
 (21,'jujutsu-kaisen','Магическая битва','Jujutsu Kaisen. Школьник проглатывает проклятый артефакт и становится сосудом для древнего демона, а затем поступает в школу магов.','tv',2020,'16+',NULL,24,'mappa','action,fantasy,school','published'),
 (22,'spy-x-family','Семья шпиона','Spy x Family. Шпиону для задания нужна семья, и он берёт в дом девочку-телепата и жену, которая втайне работает наёмной убийцей.','tv',2022,'16+',NULL,25,'wit-studio,cloverworks','comedy,action,slice-of-life','published'),
 (23,'cyberpunk-edgerunners','Киберпанк: Бегущие по краю','Cyberpunk: Edgerunners. Уличный парень из Найт-Сити ставит военный имплант и становится наёмником, всё глубже погружаясь в кровавый мир корпораций.','ona',2022,'18+',NULL,10,'trigger','sci-fi,action','published'),
 (24,'frieren','Провожающая в последний путь Фрирен','Sousou no Frieren. Эльфийка-маг переживает своих товарищей по победе над Королём демонов и отправляется в новое путешествие, чтобы понять людей.','tv',2023,'16+',2,28,'madhouse','fantasy,adventure,drama','published'),
 (25,'draft-unreleased-one','Черновик: не опубликован','Скрытая запись для проверки 404.','tv',2026,'18+',NULL,3,'madhouse','drama','draft'),
 (26,'draft-unreleased-two','Черновик: второй','Скрытая запись для проверки 404.','ova',2026,'18+',NULL,2,'bones','comedy','draft');

INSERT INTO anime (slug, title, synopsis, kind, year, age_rating, status, featured_rank, published_at, created_at)
SELECT slug, title, synopsis, kind, year, age, status, featured,
       CASE WHEN status = 'published' THEN now() - (30 - n) * interval '1 day' - interval '6 hour' END,
       now() - (30 - n) * interval '1 day' - interval '6 hour'
FROM seed_anime ORDER BY n;

INSERT INTO anime_genres (anime_id, genre_id)
SELECT a.id, g.id FROM seed_anime s JOIN anime a USING (slug) JOIN genres g ON g.slug = ANY (string_to_array(s.genres, ','));
INSERT INTO anime_studios (anime_id, studio_id)
SELECT a.id, st.id FROM seed_anime s JOIN anime a USING (slug) JOIN studios st ON st.slug = ANY (string_to_array(s.studios, ','));

-- Серии: у нечётных сериалов две последние серии ещё черновики (проверка 404 на неопубликованном эпизоде).
INSERT INTO episodes (anime_id, number, title, status, published_at)
SELECT a.id, e.n, CASE WHEN s.eps = 1 THEN 'Фильм' ELSE 'Серия ' || e.n END, st.status,
       CASE WHEN st.status = 'published' THEN now() - ((s.eps - e.n) * 30 + (30 - s.n) * 5) * interval '1 hour' END
FROM seed_anime s JOIN anime a USING (slug), generate_series(1, s.eps) AS e(n),
LATERAL (SELECT CASE WHEN s.status = 'published' AND (s.eps = 1 OR s.n % 2 = 0 OR e.n <= s.eps - 2)
                     THEN 'published'::content_status ELSE 'draft' END AS status) st;
COMMIT;
