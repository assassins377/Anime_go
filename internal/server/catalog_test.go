package server

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"goanime/internal/catalog"
	"goanime/internal/flags"
	"goanime/web/view"
)

type fakeCatalog struct {
	got   *catalog.Query
	err   error
	total int
}

func (f fakeCatalog) List(_ context.Context, q catalog.Query) (view.Listing, error) {
	if f.got != nil {
		*f.got = q
	}
	cards := []view.Card{{Slug: "orbit", Title: "Орбита <b>", KindLabel: "OVA", Year: 2025, AgeRating: "18+", CoverURL: view.CoverURL(3)}}
	return view.Listing{Cards: cards, Total: f.total,
		GenreOptions:   []view.Option{{Value: "drama", Label: "Драма"}, {Value: "comedy", Label: "Комедия"}},
		ExcludeOptions: []view.Option{{Value: "drama", Label: "Драма"}, {Value: "comedy", Label: "Комедия"}},
		StudioOptions:  []view.Option{{Value: "madhouse", Label: "Madhouse"}},
	}, f.err
}

var catalogFiltersOnFlags = flags.File{CurrentLevel: "L1", Flags: map[string]flags.Flag{"catalog_filters": {Level: "L3", Default: true}}}

func req(t *testing.T, d Deps, method, path string) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	New(d).ServeHTTP(rec, Adult(httptest.NewRequest(method, path, nil)))
	return rec
}

func TestCatalogFiltersPassedAndPaged(t *testing.T) {
	var got catalog.Query
	rec := req(t, Deps{Catalog: fakeCatalog{got: &got, total: 100}}, http.MethodGet, "/catalog?genre=drama&kind=ova&year=2020&status=ongoing&sort=year&page=2&foo=bar")
	if rec.Code != http.StatusOK {
		t.Fatalf("code %d", rec.Code)
	}
	if got.Genre != "drama" || got.Kind != "ova" || got.Status != "ongoing" || got.Year != 2020 || got.Sort != "year" || got.Page != 2 {
		t.Fatalf("%+v", got)
	}
	b := rec.Body.String()
	for _, w := range []string{"Каталог", "Найдено: 100", `aria-current="page"`, "page=3", "status=ongoing", `name="status"`, `<option value="ongoing" selected>Выходит</option>`, "/anime/orbit", `method="get"`} {
		if !strings.Contains(b, w) {
			t.Errorf("нет %q", w)
		}
	}
	if strings.Contains(b, "<b>") || strings.Contains(b, "foo=bar") {
		t.Error("неэкранированные данные или протёкший неизвестный параметр")
	}
}

func TestCatalogBadParams400(t *testing.T) {
	for _, p := range []string{"/catalog?page=501", "/catalog?page=0", "/catalog?sort=trending", "/catalog?kind=x", "/catalog?status=x", "/search?q=a&status=finished", "/catalog?year=1800", "/search?q=" + strings.Repeat("a", 101), "/catalog?page=1&page=2", "/catalog?genre=drama&exclude=drama", "/catalog?year=2020&year_from=2010", "/catalog?year_from=2020&year_to=2010", "/catalog?studio=Drama", "/catalog?year_from=1949"} {
		if c := req(t, Deps{Catalog: fakeCatalog{}}, http.MethodGet, p).Code; c != http.StatusBadRequest {
			t.Errorf("%s: %d", p, c)
		}
	}
}

func TestCatalogSortRatingFlagOn(t *testing.T) {
	var got catalog.Query
	rec := req(t, Deps{Catalog: fakeCatalog{got: &got, total: 50}, Flags: ratingsOnFlags}, http.MethodGet, "/catalog?sort=rating&genre=drama&page=2")
	if rec.Code != http.StatusOK {
		t.Fatalf("code %d", rec.Code)
	}
	if got.Sort != catalog.SortRating || got.Genre != "drama" || got.Page != 2 {
		t.Fatalf("%+v", got)
	}
	b := rec.Body.String()
	for _, w := range []string{`value="rating" selected`, "По оценкам", "sort=rating", "page=3", "genre=drama"} {
		if !strings.Contains(b, w) {
			t.Errorf("нет %q", w)
		}
	}
}

func TestCatalogSortRatingFlagOffFallsBack(t *testing.T) {
	var got catalog.Query
	rec := req(t, Deps{Catalog: fakeCatalog{got: &got, total: 24}}, http.MethodGet, "/catalog?sort=rating")
	if rec.Code != http.StatusOK {
		t.Fatalf("code %d", rec.Code)
	}
	if got.Sort != "new" {
		t.Fatalf("ожидали подмену на new, получили %+v", got)
	}
	b := rec.Body.String()
	for _, w := range []string{"По оценкам", `value="rating"`, "sort=rating"} {
		if strings.Contains(b, w) {
			t.Errorf("при выключенном флаге протекло %q", w)
		}
	}
}

var popularOnFlags = flags.File{CurrentLevel: "L3", Flags: map[string]flags.Flag{"popular_sort": {Level: "L3", Default: true}}}

func TestCatalogSortPopularFlagOn(t *testing.T) {
	var got catalog.Query
	rec := req(t, Deps{Catalog: fakeCatalog{got: &got, total: 50}, Flags: popularOnFlags}, http.MethodGet, "/catalog?sort=popular&genre=drama&page=2")
	if rec.Code != http.StatusOK {
		t.Fatalf("code %d", rec.Code)
	}
	if got.Sort != catalog.SortPopular || got.Genre != "drama" || got.Page != 2 {
		t.Fatalf("%+v", got)
	}
	b := rec.Body.String()
	for _, w := range []string{`value="popular" selected`, "По популярности", "sort=popular", "page=3", "genre=drama"} {
		if !strings.Contains(b, w) {
			t.Errorf("нет %q", w)
		}
	}
}

func TestCatalogSortPopularFlagOffFallsBack(t *testing.T) {
	var got catalog.Query
	rec := req(t, Deps{Catalog: fakeCatalog{got: &got, total: 24}}, http.MethodGet, "/catalog?sort=popular")
	if rec.Code != http.StatusOK {
		t.Fatalf("code %d", rec.Code)
	}
	if got.Sort != "new" {
		t.Fatalf("ожидали подмену на new, получили %+v", got)
	}
	b := rec.Body.String()
	for _, w := range []string{"По популярности", `value="popular"`, "sort=popular"} {
		if strings.Contains(b, w) {
			t.Errorf("при выключенном флаге протекло %q", w)
		}
	}
}

func TestSearchWithoutQueryDoesNotHitDB(t *testing.T) {
	rec := req(t, Deps{Catalog: fakeCatalog{err: errors.New("must not be called")}}, http.MethodGet, "/search")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "Введите название") {
		t.Fatalf("code %d", rec.Code)
	}
}

func TestCatalogDBError500(t *testing.T) {
	rec := req(t, Deps{Catalog: fakeCatalog{err: errors.New("pg secret")}}, http.MethodGet, "/catalog")
	if rec.Code != http.StatusInternalServerError || strings.Contains(rec.Body.String(), "secret") {
		t.Fatalf("code %d", rec.Code)
	}
}

func TestCatalogHead(t *testing.T) {
	rec := req(t, Deps{Catalog: fakeCatalog{}}, http.MethodHead, "/catalog")
	if rec.Code != http.StatusOK || rec.Body.Len() != 0 {
		t.Fatalf("code %d len %d", rec.Code, rec.Body.Len())
	}
}

func TestRatingsHiddenInCatalog(t *testing.T) {
	b := req(t, Deps{Catalog: fakeCatalog{}}, http.MethodGet, "/catalog").Body.String()
	for _, s := range []string{"★", "rating", "Топ по оценкам", "По популярности", `value="popular"`, "/articles", "/login"} {
		if strings.Contains(b, s) {
			t.Errorf("в каталоге элемент старшего уровня %q", s)
		}
	}
}

func TestSearchPageHeaderAndNav(t *testing.T) {
	navCurrent := func(b, href string) bool {
		return strings.Contains(b, `href="`+href+`" aria-current="page"`)
	}
	s := req(t, Deps{Catalog: fakeCatalog{total: 1}}, http.MethodGet, "/search?q=orb").Body.String()
	if navCurrent(s, "/catalog") {
		t.Error("на /search подсвечен пункт «Каталог»")
	}
	for _, w := range []string{`<h1 class="catalog-h1">Поиск</h1>`, `class="catalog-lead"`, "другим названиям", `class="search-ico"`, `aria-label="Найти"`, `<label class="sr" for="q">`} {
		if !strings.Contains(s, w) {
			t.Errorf("/search: нет %q", w)
		}
	}
	c := req(t, Deps{Catalog: fakeCatalog{total: 1}}, http.MethodGet, "/catalog").Body.String()
	if !navCurrent(c, "/catalog") {
		t.Error("на /catalog не подсвечен «Каталог»")
	}
	if strings.Contains(c, `class="catalog-lead"`) {
		t.Error("подпись поиска протекла в каталог")
	}
}

func TestCatalogAdvancedFiltersPassedAndPaged(t *testing.T) {
	var got catalog.Query
	rec := req(t, Deps{Catalog: fakeCatalog{got: &got, total: 100}, Flags: catalogFiltersOnFlags}, http.MethodGet,
		"/catalog?genre=drama&genre=comedy&exclude=slice-of-life&studio=madhouse&year_from=2010&year_to=2022&kind=tv&status=completed&sort=year&page=2")
	if rec.Code != http.StatusOK {
		t.Fatalf("code %d", rec.Code)
	}
	if len(got.Genres) != 2 || got.Genres[0] != "drama" || got.Genres[1] != "comedy" || got.Genre != "" ||
		len(got.Exclude) != 1 || got.Exclude[0] != "slice-of-life" || len(got.Studios) != 1 || got.Studios[0] != "madhouse" ||
		got.YearFrom != 2010 || got.YearTo != 2022 || got.Kind != "tv" || got.Status != "completed" || got.Sort != "year" || got.Page != 2 {
		t.Fatalf("%+v", got)
	}
	b := rec.Body.String()
	for _, w := range []string{"Исключить жанры", "Студии", "Год от", "Год до", `name="exclude"`, `name="studio"`, `name="year_from"`, `name="year_to"`,
		`type="checkbox"`, "genre=drama", "genre=comedy", "exclude=slice-of-life", "studio=madhouse", "year_from=2010", "year_to=2022",
		"status=completed", "page=3", `method="get"`, `for="filters-open"`, `id="filters-open"`} {
		if !strings.Contains(b, w) {
			t.Errorf("нет %q", w)
		}
	}
	if strings.Contains(b, `type="radio" name="genre"`) || strings.Contains(b, "rating") {
		t.Error("при расширенных фильтрах не должно быть радио жанра и подстроки rating")
	}
}

func TestCatalogAdvancedFiltersFlagOff(t *testing.T) {
	var got catalog.Query
	rec := req(t, Deps{Catalog: fakeCatalog{got: &got, total: 100}}, http.MethodGet,
		"/catalog?genre=drama&genre=comedy&exclude=slice-of-life&studio=madhouse&year_from=2010&year_to=2022&kind=tv")
	if rec.Code != http.StatusOK {
		t.Fatalf("code %d", rec.Code)
	}
	if got.Genre != "drama" || len(got.Genres) != 1 || got.Exclude != nil || got.Studios != nil || got.YearFrom != 0 || got.YearTo != 0 || got.Kind != "tv" {
		t.Fatalf("флаг выкл: %+v", got)
	}
	b := rec.Body.String()
	for _, w := range []string{"Исключить жанры", "Студии", "Год от", "Год до", "exclude=", "studio=", "year_from=", "year_to=", "genre=comedy", `type="checkbox" name="genre"`} {
		if strings.Contains(b, w) {
			t.Errorf("при выключенном флаге протекло %q", w)
		}
	}
	if !strings.Contains(b, `type="radio" name="genre"`) || !strings.Contains(b, "genre=drama") || !strings.Contains(b, "kind=tv") {
		t.Error("одиночные фильтры и радио должны остаться")
	}
}
