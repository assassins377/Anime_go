package templates

import (
	"bytes"
	"context"
	"os"
	"strings"
	"testing"

	"goanime/web/view"
)

func render(t *testing.T, f view.Flags) string {
	t.Helper()
	var b bytes.Buffer
	h := view.Home{NewInCatalog: []view.Card{{Slug: "a", Title: "Т", KindLabel: "OVA", Year: 2020, AgeRating: "18+", CoverURL: view.CoverURL(1)}}}
	if err := Home(view.Page{Title: "Главная", Flags: f}, h).Render(context.Background(), &b); err != nil {
		t.Fatal(err)
	}
	return b.String()
}

func TestLayoutHidesFlaggedElements(t *testing.T) {
	off := render(t, view.Flags{})
	for _, s := range []string{"/articles", "/login", "/feedback", "/lang", "/en", "★"} {
		if strings.Contains(off, s) {
			t.Errorf("при выключенных флагах в HTML есть %q", s)
		}
	}
	on := render(t, view.Flags{Articles: true, AuthUI: true, Feedback: true, I18nEN: true})
	for _, s := range []string{"/articles", "/login", "/feedback", "/lang"} {
		if !strings.Contains(on, s) {
			t.Errorf("при включённом флаге нет %q", s)
		}
	}
}

func TestEmptyHome(t *testing.T) {
	var b bytes.Buffer
	if err := Home(view.Page{Title: "Главная"}, view.Home{}).Render(context.Background(), &b); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(b.String(), "Каталог пока пуст") {
		t.Fatal("нет пустого состояния")
	}
}

// TestCardTitleTruncation — длинное название в карточке обрезается CSS (line-clamp 2), полное — в title.
func TestCardTitleTruncation(t *testing.T) {
	long := strings.Repeat("Очень длинное название тайтла ", 8)
	var b bytes.Buffer
	h := view.Home{NewInCatalog: []view.Card{{Slug: "a", Title: long, KindLabel: "TV", Year: 2020, AgeRating: "18+", CoverURL: view.CoverURL(1)}}}
	if err := Home(view.Page{Title: "Главная"}, h).Render(context.Background(), &b); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(b.String(), `class="card-title" title="`+long+`"`) {
		t.Fatal("у названия карточки нет title с полным текстом")
	}
	css, err := os.ReadFile("../styles/20-home.css")
	if err != nil {
		t.Fatal(err)
	}
	for _, w := range []string{"-webkit-line-clamp:2", "text-overflow:ellipsis"} {
		if !strings.Contains(string(css), w) {
			t.Errorf("нет %s в стилях карточки", w)
		}
	}
}

// Годы в боковой колонке: последнее десятилетие — списком, более ранние свёрнуты в <details> со счётчиком.
func TestHomeYearsCollapsed(t *testing.T) {
	var b bytes.Buffer
	h := view.Home{Years: []view.Facet{{Label: "2023", URL: "/years/2023", Count: 2}, {Label: "2019", URL: "/years/2019", Count: 4}, {Label: "2011", URL: "/years/2011", Count: 1}}}
	if err := Home(view.Page{Title: "Главная"}, h).Render(context.Background(), &b); err != nil {
		t.Fatal(err)
	}
	s := b.String()
	for _, w := range []string{`<h3>2020-е</h3>`, `<a href="/years/2023">2023</a>`,
		`<details class="year-group"><summary>2010-е <span class="count">5</span></summary>`, `<a href="/years/2011">2011</a>`} {
		if !strings.Contains(s, w) {
			t.Errorf("нет %q", w)
		}
	}
	if strings.Contains(s, "<h3>2010-е</h3>") {
		t.Error("старое десятилетие не свёрнуто")
	}
}

// Плашка возраста несёт рейтинг в data-age (цвет по рейтингу, как в макете).
func TestAgeBadgeDataAttr(t *testing.T) {
	if s := render(t, view.Flags{}); !strings.Contains(s, `<span class="age" data-age="18+">18+</span>`) {
		t.Error("нет data-age у плашки возраста")
	}
}

// Плашка 18+ меняет цвет при наведении (синий --age-18-hover), не «залипает» на таче, без анимации при reduced-motion.
func TestAgeBadgeHoverCSS(t *testing.T) {
	css, err := os.ReadFile("../styles/20-home.css")
	if err != nil {
		t.Fatal(err)
	}
	tok, err := os.ReadFile("../styles/00-tokens.css")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(tok), "--age-18-hover:#2563eb") {
		t.Error("в токенах нет --age-18-hover:#2563eb")
	}
	s := string(css)
	for _, w := range []string{
		"@media (hover: hover)",
		"@media (prefers-reduced-motion: reduce)",
		`.age[data-age="18+"]`,
		`.age-inline[data-age="18+"]:hover`,
		".age-note:hover",
		`.card a:focus-visible .age[data-age="18+"]`,
		"background:var(--age-18-hover)",
		"transition:none",
	} {
		if !strings.Contains(s, w) {
			t.Errorf("нет %q в стилях плашки 18+", w)
		}
	}
}

// Каталог по макету: заголовок над обеими колонками, поле названия — в фильтрах,
// над выдачей «Найдено» и сортировка; при пустой выдаче сортировка сохраняется скрытым полем.
func TestCatalogLayout(t *testing.T) {
	sorts := []view.Option{{Value: "new", Label: "Новые"}, {Value: "title", Label: "По названию", Selected: true}}
	page := func(c view.CatalogPage) string {
		var b bytes.Buffer
		if err := Catalog(view.Page{Title: "Каталог"}, c).Render(context.Background(), &b); err != nil {
			t.Fatal(err)
		}
		return b.String()
	}
	full := page(view.CatalogPage{Heading: "Каталог", Action: "/catalog", Q: "луна", SortOptions: sorts, Listing: view.Listing{Total: 1,
		Cards: []view.Card{{Slug: "a", Title: "Т", KindLabel: "OVA", Year: 2020, AgeRating: "18+", CoverURL: view.CoverURL(1)}}}})
	h1, aside, q, bar := strings.Index(full, `<h1 class="catalog-h1">Каталог</h1>`), strings.Index(full, `<aside`), strings.Index(full, `id="f-q"`), strings.Index(full, `class="catalog-bar"`)
	if h1 < 0 || aside < 0 || h1 > aside {
		t.Errorf("заголовок должен идти до колонки фильтров: h1=%d aside=%d", h1, aside)
	}
	if end := aside + strings.Index(full[aside:], `</form>`); q < 0 || q > end {
		t.Error("поле названия должно быть внутри формы фильтров")
	}
	if !strings.Contains(full, `value="луна"`) || bar < 0 || !strings.Contains(full, "Найдено: 1") {
		t.Error("нет значения q, строки над выдачей или счётчика")
	}
	if strings.Contains(full, `type="hidden"`) {
		t.Error("при непустой выдаче скрытое поле сортировки не нужно")
	}
	empty := page(view.CatalogPage{Heading: "Каталог", Action: "/catalog", Q: "zzz", SortOptions: sorts})
	if !strings.Contains(empty, `<input type="hidden" form="filters" name="sort" value="title">`) {
		t.Error("при пустой выдаче выбранная сортировка должна уходить с формой")
	}
	if strings.Contains(empty, `class="catalog-bar"`) || !strings.Contains(empty, "Ничего не найдено.") {
		t.Error("пустая выдача: без строки сортировки, с сообщением")
	}
}

// Плашки админки — в потоке текста: общий .badge (бейдж карточки сайта) позиционирован абсолютно
// и без сброса улетал в угол страницы (статус тайтла/эпизода, состояние задачи видео).
func TestAdminBadgeNotAbsolute(t *testing.T) {
	b, err := os.ReadFile("../styles/40-admin.css")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), ".admin .badge{position:static") {
		t.Fatal("в 40-admin.css нет сброса position для .admin .badge")
	}
}

func TestContinueWatchingBlock(t *testing.T) {
	var b bytes.Buffer
	h := view.Home{CSRF: "tok", Continue: []view.ContinueItem{{
		EpisodeID: 7, AnimeTitle: "Фонарь <b>", Number: 2, Percent: 16, CoverURL: view.CoverURL(1), URL: "/anime/lantern/episodes/2",
	}}}
	if err := Home(view.Page{Title: "Главная"}, h).Render(context.Background(), &b); err != nil {
		t.Fatal(err)
	}
	s := b.String()
	for _, w := range []string{`id="continue"`, "Продолжить просмотр", `href="/anime/lantern/episodes/2"`, "серия 2",
		`class="history-bar continue-bar"`, `value="16"`, `href="/account/history"`, `src="` + view.CoverURL(1),
		`action="/account/continue/7"`, `name="_csrf" value="tok"`, "Убрать", `aria-label="Убрать «Фонарь &lt;b&gt;», серия 2"`} {
		if !strings.Contains(s, w) {
			t.Errorf("нет %q", w)
		}
	}
	if strings.Contains(s, "<b>") || strings.Contains(s, `style=`) {
		t.Error("нет экранирования или есть inline-стиль")
	}
	start := strings.Index(s, `href="/anime/lantern/episodes/2"`)
	if start < 0 {
		t.Fatal("нет ссылки карточки")
	}
	after := s[start:]
	closeA, form := strings.Index(after, "</a>"), strings.Index(after, "<form")
	if form >= 0 && closeA >= 0 && form < closeA {
		t.Error("форма внутри ссылки")
	}
	var empty bytes.Buffer
	if err := Home(view.Page{Title: "Главная"}, view.Home{}).Render(context.Background(), &empty); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(empty.String(), `id="continue"`) {
		t.Error("пустой блок нарисован")
	}
	var noTok bytes.Buffer
	if err := Home(view.Page{Title: "Главная"}, view.Home{Continue: []view.ContinueItem{{
		EpisodeID: 7, AnimeTitle: "Фонарь", Number: 1, URL: "/anime/lantern/episodes/1",
	}}}).Render(context.Background(), &noTok); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(noTok.String(), "continue-hide") || strings.Contains(noTok.String(), "Убрать") {
		t.Error("кнопка без CSRF")
	}
}

func TestRatingBlockStates(t *testing.T) {
	render := func(r view.RatingBlock) string {
		t.Helper()
		var b bytes.Buffer
		a := view.AnimePage{Slug: "lantern", Title: "Фонарь", KindLabel: "OVA", Year: 2021, AgeRating: "18+", Rating: r}
		if err := Anime(view.Page{Title: "Фонарь"}, a).Render(context.Background(), &b); err != nil {
			t.Fatal(err)
		}
		return b.String()
	}
	if s := render(view.RatingBlock{}); strings.Contains(s, `id="rating"`) || strings.Contains(s, "★") || strings.Contains(s, "Оценка") {
		t.Fatal("блок без флага")
	}
	sum := view.RatingSummary{Votes: 128, Score: "4.3"}
	can := render(view.RatingBlock{On: true, Summary: sum, State: view.RatingCan, Mine: 4, CSRF: "tok<", Action: "/account/ratings/lantern"})
	for _, w := range []string{`id="rating"`, `<dt>Оценка</dt>`, `href="#rating"`, "<strong>4.3</strong>", "из 5 · 128 оценок", `action="/account/ratings/lantern"`,
		`name="_csrf" value="tok&lt;"`, "<legend>Ваша оценка</legend>", `aria-label="Поставить 1 из 5"`, `name="score" value="5"`,
		`aria-pressed="true"`, "Ваша оценка: <strong>4</strong> из 5.", `name="score" value="0"`, "Снять оценку"} {
		if !strings.Contains(can, w) {
			t.Errorf("форма: нет %q", w)
		}
	}
	if strings.Count(can, `aria-pressed="true"`) != 1 || strings.Count(can, `class="rating-btn on"`) != 4 || strings.Contains(can, "style=") {
		t.Error("отметка своей оценки или inline-стиль")
	}
	if !strings.Contains(render(view.RatingBlock{On: true, State: view.RatingCan, CSRF: "t", Action: "/x"}), "Нет оценок") {
		t.Error("нет «Нет оценок»")
	}
	guest := render(view.RatingBlock{On: true, Summary: view.RatingSummary{Votes: 2}, Login: "/account/login?next=%2Fanime%2Flantern"})
	if !strings.Contains(guest, "Оценок пока мало") || !strings.Contains(guest, `href="/account/login?next=%2Fanime%2Flantern"`) || strings.Contains(guest, "rating-form") {
		t.Errorf("гость:\n%s", guest)
	}
	if s := render(view.RatingBlock{On: true}); strings.Contains(s, "Войдите") || !strings.Contains(s, "Гость оценку не сохраняет") {
		t.Error("гость без аккаунтов: ссылка на вход")
	}
	if s := render(view.RatingBlock{On: true, State: view.RatingUnconfirmed, CSRF: "t"}); !strings.Contains(s, "Подтвердите адрес почты") || strings.Contains(s, "rating-form") {
		t.Error("неподтверждённый")
	}
	un := render(view.RatingBlock{On: true, State: view.RatingUnavailable, Mine: 2, CSRF: "t", Action: "/account/ratings/lantern"})
	if !strings.Contains(un, "когда он доступен для просмотра") || strings.Contains(un, `name="score" value="2"`) || !strings.Contains(un, `name="score" value="0"`) {
		t.Errorf("недоступен:\n%s", un)
	}
}

func TestCardScoreAndTopRated(t *testing.T) {
	var b bytes.Buffer
	c := view.Card{ID: 1, Slug: "lantern", Title: "Фонарь", KindLabel: "OVA", Year: 2021, AgeRating: "18+", CoverURL: view.CoverURL(1)}
	scored := c
	scored.Score, scored.Votes = "4.6", 210
	h := view.Home{NewInCatalog: []view.Card{c}, TopRated: []view.Card{scored}}
	if err := Home(view.Page{Title: "Главная"}, h).Render(context.Background(), &b); err != nil {
		t.Fatal(err)
	}
	s := b.String()
	for _, w := range []string{`id="top-h"`, "Топ по оценкам", "минимум 10 оценок", `class="card-score"`, "4.6 (210)", `<span class="sr">Оценка 4.6 из 5, 210 оценок</span>`} {
		if !strings.Contains(s, w) {
			t.Errorf("нет %q", w)
		}
	}
	if strings.Count(s, `class="card-score"`) != 1 {
		t.Error("оценка на карточке без оценки")
	}
	// «Топ по оценкам» занимает место «Новых в каталоге» (ADR 0031).
	if strings.Contains(s, "Новые в каталоге") || strings.Contains(s, `id="new-h"`) {
		t.Error("при непустом топе остались «Новые в каталоге»")
	}
	var empty bytes.Buffer
	if err := Home(view.Page{Title: "Главная"}, view.Home{NewInCatalog: []view.Card{c}}).Render(context.Background(), &empty); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(empty.String(), "Топ по оценкам") || strings.Contains(empty.String(), "★") {
		t.Error("топ или звезда без оценок")
	}
	// Пустой топ (нет тайтлов от 10 оценок) — главная не пустеет: снова «Новые в каталоге».
	if !strings.Contains(empty.String(), "Новые в каталоге") || !strings.Contains(empty.String(), `href="/anime/lantern"`) {
		t.Error("пустой топ: нет «Новых в каталоге»")
	}
}

func TestTitleContinueMarkup(t *testing.T) {
	var b bytes.Buffer
	a := view.AnimePage{Slug: "lantern", Title: "Фонарь <i>", KindLabel: "OVA", Year: 2021, AgeRating: "18+", CoverURL: view.CoverURL(1),
		Progress: view.TitleProgress{URL: "/anime/lantern/episodes/2", Number: 2, CSRF: "tok", Clear: true, Notice: "Прогресс этого тайтла удалён."}}
	if err := Anime(view.Page{Title: "t"}, a).Render(context.Background(), &b); err != nil {
		t.Fatal(err)
	}
	s := b.String()
	for _, w := range []string{`class="title-continue"`, `href="/anime/lantern/episodes/2"`, "Продолжить: серия 2",
		`action="/account/history/title/lantern/clear"`, `name="_csrf" value="tok"`, "Удалить прогресс", "Прогресс этого тайтла удалён."} {
		if !strings.Contains(s, w) {
			t.Errorf("нет %q", w)
		}
	}
	if strings.Contains(s, "<i>") {
		t.Error("название не экранировано")
	}
}

func TestCatalogAdvancedFilterMarkup(t *testing.T) {
	page := func(flags view.Flags, c view.CatalogPage) string {
		var b bytes.Buffer
		c.Heading, c.Action = "Каталог", "/catalog"
		if err := Catalog(view.Page{Title: "Каталог", Flags: flags}, c).Render(context.Background(), &b); err != nil {
			t.Fatal(err)
		}
		return b.String()
	}
	listing := view.Listing{
		Total:          1,
		Cards:          []view.Card{{Slug: "a", Title: "Т", KindLabel: "OVA", Year: 2020, AgeRating: "18+", CoverURL: view.CoverURL(1)}},
		GenreOptions:   []view.Option{{Value: "drama", Label: "Драма", Selected: true}, {Value: "comedy", Label: "Комедия"}},
		ExcludeOptions: []view.Option{{Value: "drama", Label: "Драма"}, {Value: "comedy", Label: "Комедия", Selected: true}},
		StudioOptions:  []view.Option{{Value: "madhouse", Label: "Madhouse", Selected: true}},
	}
	on := page(view.Flags{CatalogFilters: true}, view.CatalogPage{Listing: listing,
		YearFromOptions: []view.Option{{Value: "2010", Label: "2010", Selected: true}},
		YearToOptions:   []view.Option{{Value: "2022", Label: "2022", Selected: true}},
	})
	for _, w := range []string{`name="genre"`, `name="exclude"`, `name="studio"`, `name="year_from"`, `name="year_to"`,
		`type="checkbox"`, "Исключить жанры", "Студии", "Год от", "Год до", `value="drama" checked`,
		`name="exclude" value="comedy" checked`, `value="madhouse" checked`, `method="get"`, `id="filters-open"`, `for="filters-open"`} {
		if !strings.Contains(on, w) {
			t.Errorf("флаг вкл: нет %q", w)
		}
	}
	if strings.Contains(on, `type="radio" name="genre"`) || strings.Contains(on, `id="f-year"`) || strings.Contains(on, "rating") {
		t.Error("при диапазоне не должно быть радио жанра, одиночного year и подстроки rating")
	}
	// Точный год (как /years/{year}) — один список, не диапазон.
	exact := page(view.Flags{CatalogFilters: true}, view.CatalogPage{Listing: view.Listing{
		GenreOptions: listing.GenreOptions,
		YearOptions:  []view.Option{{Value: "2020", Label: "2020", Selected: true}},
	}})
	if !strings.Contains(exact, `id="f-year"`) || strings.Contains(exact, `name="year_from"`) {
		t.Error("при выбранном точном годе должен быть один список year")
	}
	off := page(view.Flags{}, view.CatalogPage{Listing: view.Listing{GenreOptions: listing.GenreOptions, YearOptions: []view.Option{{Value: "2020", Label: "2020"}}}})
	if !strings.Contains(off, `type="radio" name="genre"`) || strings.Contains(off, "Исключить жанры") || strings.Contains(off, `name="year_from"`) {
		t.Error("флаг выкл: старая форма")
	}
}
