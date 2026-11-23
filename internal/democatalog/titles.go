// Package democatalog — демонстрационные карточки каталога (ADR 0072).
// Только фактические метаданные (название, год, тип, жанры); описания написаны заново,
// постеры — программные заглушки, серий и записей прав нет.
package democatalog

// Prefix — машинный признак демо-тайтла (слаг). Без смены схемы.
const Prefix = "demo-"

// Title — одна демо-карточка. Source — URL источника фактов (название, год), не показывается на сайте.
type Title struct {
	Slug, Title, TitleEn, Alt, Synopsis string
	Kind, Release                       string
	Year                                int
	Genres                              []string
	Source                              string
}

// StandardGenres — жанры сайта (как в db/seed/seed.sql). При seed создаются, если их ещё нет;
// purge их не удаляет.
var StandardGenres = []struct{ Slug, Name, NameEn string }{
	{"action", "Экшен", "Action"},
	{"adventure", "Приключения", "Adventure"},
	{"comedy", "Комедия", "Comedy"},
	{"drama", "Драма", "Drama"},
	{"fantasy", "Фэнтези", "Fantasy"},
	{"mystery", "Детектив", "Mystery"},
	{"romance", "Романтика", "Romance"},
	{"school", "Школа", "School"},
	{"sci-fi", "Фантастика", "Sci-Fi"},
	{"slice-of-life", "Повседневность", "Slice of Life"},
	{"sports", "Спорт", "Sports"},
	{"thriller", "Триллер", "Thriller"},
}

// Titles — набор демонстрационных карточек (2025–2026). Возрастной рейтинг при вставке всегда 18+
// (допустимые значения сайта: 16+ и 18+; выбран более строгий).
var Titles = []Title{
	{
		Slug: "demo-kusuriya-s2", Title: "Монолог фармацевта 2", TitleEn: "The Apothecary Diaries Season 2",
		Alt: "Kusuriya no Hitorigoto 2nd Season", Kind: "tv", Year: 2025, Release: "completed",
		Genres:   []string{"drama", "mystery"},
		Source:   "https://shikimori.one/animes/status/released/season/2025",
		Synopsis: "Демо. Карточка каталога о телесериале 2025 года в жанрах драма и детектив: продолжение истории придворной фармацевтки, которое широко обсуждалось в сезоне. Это демонстрационная запись Hentaiplus — без серий, без официальных изображений и без лицензии на показ. Сюжет здесь не пересказывается.",
	},
	{
		Slug: "demo-solo-leveling-s2", Title: "Поднятие уровня в одиночку 2: Восстаньте из тени", TitleEn: "Solo Leveling Season 2: Arise from the Shadow",
		Alt: "Ore dake Level Up na Ken Season 2: Arise from the Shadow", Kind: "tv", Year: 2025, Release: "completed",
		Genres:   []string{"action", "fantasy"},
		Source:   "https://shikimori.one/animes/status/released/season/2025",
		Synopsis: "Демо. Карточка о втором сезоне боевого фэнтези 2025 года, одном из самых заметных продолжений того года. Демонстрационная запись сайта: видео нет, обложка сгенерирована, права на показ не оформлялись. Содержание оригинала в этом тексте не излагается.",
	},
	{
		Slug: "demo-dandadan-s2", Title: "Дандадан 2", TitleEn: "Dan Da Dan Season 2",
		Alt: "Dandadan 2nd Season", Kind: "tv", Year: 2025, Release: "completed",
		Genres:   []string{"action", "comedy"},
		Source:   "https://en.wikipedia.org/wiki/2025_in_animation",
		Synopsis: "Демо. Телесериал 2025 года, продолжение экшен-комедии, отмеченное в обзорах анимации того года. Карточка нужна только чтобы показать каталог: серий нет, постер — заглушка, лицензия не указывалась. Пересказа сюжета нет.",
	},
	{
		Slug: "demo-gachiakuta", Title: "Гатиакута", TitleEn: "Gachiakuta",
		Alt: "Gachiakuta", Kind: "tv", Year: 2025, Release: "completed",
		Genres:   []string{"action", "fantasy"},
		Source:   "https://en.wikipedia.org/wiki/2025_in_animation",
		Synopsis: "Демо. Новая экшен-история 2025 года, которая привлекла внимание динамичной постановкой и узнаваемым визуальным стилем. Это демо-запись без эпизодов и без официального арта. Мы не пересказываем фабулу и не претендуем на права показа.",
	},
	{
		Slug: "demo-summer-hikaru-died", Title: "Летом Хикару умер", TitleEn: "The Summer Hikaru Died",
		Alt: "Hikaru ga Shinda Natsu", Kind: "tv", Year: 2025, Release: "completed",
		Genres:   []string{"drama", "mystery", "thriller"},
		Source:   "https://en.wikipedia.org/wiki/2025_in_animation",
		Synopsis: "Демо. Телесериал 2025 года в драме, детективе и триллере, который критика отмечала среди заметных премьер лета. На сайте это только карточка для демонстрации каталога: без серий, без чужих изображений, без записи лицензии. Сюжет не излагается.",
	},
	{
		Slug: "demo-takopi", Title: "Первородный грех Такопи", TitleEn: "Takopi's Original Sin",
		Alt: "Takopii no Genzai", Kind: "ona", Year: 2025, Release: "completed",
		Genres:   []string{"drama"},
		Source:   "https://shikimori.one/animes/status/released/season/2025",
		Synopsis: "Демо. Короткий сериал 2025 года, который часто входил в списки самых обсуждаемых работ сезона. Демонстрационная карточка: эпизодов нет, постер нарисован программно, права на показ не заводились. Краткого изложения истории здесь нет.",
	},
	{
		Slug: "demo-kaoru-hana", Title: "Благоухающий цветок расцветает с достоинством", TitleEn: "The Fragrant Flower Blooms with Dignity",
		Alt: "Kaoru Hana wa Rin to Saku", Kind: "tv", Year: 2025, Release: "completed",
		Genres:   []string{"romance", "school", "drama"},
		Source:   "https://en.wikipedia.org/wiki/2025_in_animation",
		Synopsis: "Демо. Школьная драма и романтика 2025 года, которую обзоры года называли среди свежих и тепло принятых сериалов. Запись сделана для показа карточек каталога и не содержит серий, чужих иллюстраций или ссылки на лицензию. Сюжет не пересказывается.",
	},
	{
		Slug: "demo-to-be-hero-x", Title: "Быть героем Икс", TitleEn: "To Be Hero X",
		Alt: "Tu Bian Yingxiong X", Kind: "ona", Year: 2025, Release: "completed",
		Genres:   []string{"action", "sci-fi"},
		Source:   "https://shikimori.one/animes/status/released/season/2025",
		Synopsis: "Демо. Сериал 2025 года в жанрах экшен и фантастика, заметный необычной подачей истории о героях. Это демо-карточка Hentaiplus без видео и без официального арта. Прав на трансляцию мы не указываем и сюжет не пересказываем.",
	},
	{
		Slug: "demo-lord-of-mysteries", Title: "Повелитель тайн: Клоун", TitleEn: "Lord of Mysteries",
		Alt: "Guimi Zhi Zhu: Xiaochou Pian", Kind: "ona", Year: 2025, Release: "completed",
		Genres:   []string{"mystery", "fantasy", "thriller"},
		Source:   "https://shikimori.one/animes/status/released/season/2025",
		Synopsis: "Демо. Экранизация 2025 года в детективе, фэнтези и триллере, которая собрала высокую оценку зрителей в каталогах года. На сайте показана только заголовочная карточка: серий нет, обложка — заглушка. Лицензию на показ мы не оформляли и содержание не пересказываем.",
	},
	{
		Slug: "demo-sakamoto-days", Title: "Дни Сакамото", TitleEn: "Sakamoto Days",
		Alt: "Sakamoto Days", Kind: "tv", Year: 2025, Release: "completed",
		Genres:   []string{"action", "comedy"},
		Source:   "https://shikimori.one/animes/status/released/season/2025",
		Synopsis: "Демо. Телесериал 2025 года, экшен-комедия, один из заметных зимних стартов того года. Карточка демонстрационная: без эпизодов, без студийных кадров и без записи прав. Фабула оригинала в описании не излагается.",
	},
	{
		Slug: "demo-chainsaw-man-reze", Title: "Человек-бензопила: Резе", TitleEn: "Chainsaw Man Movie: Reze-hen",
		Alt: "Chainsaw Man: Reze Arc", Kind: "movie", Year: 2025, Release: "completed",
		Genres:   []string{"action", "fantasy"},
		Source:   "https://shikimori.one/animes/status/released/season/2025",
		Synopsis: "Демо. Анимационный фильм 2025 года, продолжение известной экшен-истории. Для каталога сделана только демо-карточка: ролика нет, постер сгенерирован, лицензия не указывалась. Содержание фильма здесь не пересказывается.",
	},
	{
		Slug: "demo-medalist", Title: "Медалистка", TitleEn: "Medalist",
		Alt: "Medalist", Kind: "tv", Year: 2025, Release: "completed",
		Genres:   []string{"sports", "drama"},
		Source:   "https://shikimori.one/animes/status/released/season/2025",
		Synopsis: "Демо. Спортивная драма 2025 года о фигурном катании, которая вошла в списки вышедших сериалов сезона. Это демонстрационная запись без серий и без официальных изображений. Прав на показ нет, сюжет не излагается.",
	},
	{
		Slug: "demo-frieren-s2", Title: "Провожающая в последний путь Фрирен 2", TitleEn: "Frieren: Beyond Journey's End Season 2",
		Alt: "Sousou no Frieren 2nd Season", Kind: "tv", Year: 2026, Release: "completed",
		Genres:   []string{"adventure", "drama", "fantasy"},
		Source:   "https://myanimelist.net/anime/59978",
		Synopsis: "Демо. Второй сезон фэнтези-драмы, который шёл с января по март 2026 года. Карточка нужна, чтобы показать каталог и фильтры по году: эпизодов нет, обложка — градиентная заглушка, лицензия не заводилась. Сюжет сезона не пересказывается.",
	},
	{
		Slug: "demo-jujutsu-kaisen-culling", Title: "Магическая битва: Игра на выбывание (часть 1)", TitleEn: "Jujutsu Kaisen: The Culling Game Part 1",
		Alt: "Jujutsu Kaisen: Shimetsu Kaiyuu - Zenpen", Kind: "tv", Year: 2026, Release: "completed",
		Genres:   []string{"action", "fantasy"},
		Source:   "https://myanimelist.net/anime/season/2026/winter",
		Synopsis: "Демо. Телесериал зимы 2026 года, продолжение экшен-фэнтези, указанное в сезонном каталоге. Демонстрационная карточка без видео, без чужого арта и без ссылки на договор показа. Краткого содержания здесь нет.",
	},
	{
		Slug: "demo-rezero-s4", Title: "Re:Zero. Жизнь с нуля в альтернативном мире 4", TitleEn: "Re:Zero kara Hajimeru Isekai Seikatsu 4th Season",
		Alt: "Re:Zero 4th Season", Kind: "tv", Year: 2026, Release: "completed",
		Genres:   []string{"drama", "fantasy", "thriller"},
		Source:   "https://en.wikipedia.org/wiki/2026_in_anime",
		Synopsis: "Демо. Четвёртый сезон фэнтези-драмы 2026 года, вошедший в обзоры аниме этого года. На Hentaiplus это только демо-карточка каталога: серии не загружались, постер не официальный, права не указывались. Сюжет не пересказывается.",
	},
	{
		Slug: "demo-jojo-steel-ball-run", Title: "ДжоДжо: Стил Болл Ран", TitleEn: "Steel Ball Run: JoJo's Bizarre Adventure",
		Alt: "Steel Ball Run: JoJo no Kimyou na Bouken", Kind: "ona", Year: 2026, Release: "ongoing",
		Genres:   []string{"action", "adventure"},
		Source:   "https://myanimelist.net/stacks/76537",
		Synopsis: "Демо. Новая экранизация приключенческой линии JoJo, вышедшая в 2026 году и отмеченная в подборках года. Карточка демонстрационная, без серий и без лицензии на показ. Официальные кадры не используются, сюжет не излагается.",
	},
	{
		Slug: "demo-witch-hat-atelier", Title: "Ателье колдовских колпаков", TitleEn: "Witch Hat Atelier",
		Alt: "Tongari Boushi no Atelier", Kind: "tv", Year: 2026, Release: "completed",
		Genres:   []string{"adventure", "fantasy"},
		Source:   "https://en.wikipedia.org/wiki/2026_in_anime",
		Synopsis: "Демо. Фэнтезийный телесериал 2026 года по известной манге, указанный среди премьер года. Это демо-запись каталога: видео нет, постер нарисован программой, договор показа не создавался. Содержание сериала не пересказывается.",
	},
	{
		Slug: "demo-dorohedoro-s2", Title: "Дорохедоро 2", TitleEn: "Dorohedoro Season 2",
		Alt: "Dorohedoro Season 2", Kind: "ona", Year: 2026, Release: "completed",
		Genres:   []string{"action", "fantasy"},
		Source:   "https://en.wikipedia.org/wiki/2026_in_anime",
		Synopsis: "Демо. Продолжение 2026 года к экшен-фэнтези, которое значится в списках сезона. Для демонстрации каталога заведена только карточка без эпизодов и без официального арта. Права на показ не оформлялись, сюжет не излагается.",
	},
	{
		Slug: "demo-oshi-no-ko-s3", Title: "Звёздное дитя 3", TitleEn: "Oshi no Ko Season 3",
		Alt: "[Oshi no Ko] 3rd Season", Kind: "tv", Year: 2026, Release: "completed",
		Genres:   []string{"drama", "mystery"},
		Source:   "https://en.wikipedia.org/wiki/2026_in_anime",
		Synopsis: "Демо. Третий сезон драмы 2026 года, вышедший в зимнем сезоне и отмеченный в обзоре года. Карточка нужна как пример записи каталога: серий нет, обложка — заглушка с подписью «ДЕМО». Лицензию мы не указывали и сюжет не пересказываем.",
	},
	{
		Slug: "demo-hells-paradise-s2", Title: "Адский рай 2", TitleEn: "Hell's Paradise Season 2",
		Alt: "Jigokuraku 2nd Season", Kind: "tv", Year: 2026, Release: "completed",
		Genres:   []string{"action", "adventure", "fantasy"},
		Source:   "https://myanimelist.net/anime/season/2026/winter",
		Synopsis: "Демо. Второй сезон экшен-приключения, который шёл зимой 2026 года по сезонному каталогу. Демонстрационная запись без видео, без чужих иллюстраций и без записи прав. Краткого пересказа истории нет.",
	},
}
