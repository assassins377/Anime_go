package catalog

import (
	"net/url"
	"strings"
	"testing"
)

func TestParseOK(t *testing.T) {
	v, _ := url.ParseQuery("q=+Фонарь+&genre=slice-of-life&year=2021&kind=ova&status=ongoing&sort=title&page=3&utm_source=x")
	q, err := Parse(v)
	if err != nil {
		t.Fatal(err)
	}
	if q.Q != "Фонарь" || q.Genre != "slice-of-life" || q.Year != 2021 || q.Kind != "ova" || q.Status != "ongoing" || q.Sort != "title" || q.Page != 3 {
		t.Fatalf("%+v", q)
	}
	if q.Offset() != 48 {
		t.Fatalf("offset %d", q.Offset())
	}
	if got := q.Values(1).Get("status"); got != "ongoing" {
		t.Fatalf("status не сохраняется в ссылках: %q", got)
	}
	if got := q.Values(1).Encode(); strings.Contains(got, "utm") || strings.Contains(got, "page") {
		t.Fatalf("values %s", got)
	}
}

func TestParseDefaults(t *testing.T) {
	q, err := Parse(url.Values{"genre": {""}, "year": {" "}})
	if err != nil || q.Sort != "new" || q.Page != 1 || q.Genre != "" || q.Year != 0 {
		t.Fatalf("%+v %v", q, err)
	}
}

func TestParseBad(t *testing.T) {
	for _, s := range []string{
		"page=0", "page=501", "page=abc", "page=-1", "page=1&page=2",
		"year=1949", "year=2101", "year=20x1",
		"kind=special", "sort=trending",
		"status=released", "status=ONGOING", "status=draft", "status=1", "status=completed&status=ongoing",
		"genre=Drama", "genre=../x", "genre=a--b",
		"q=" + strings.Repeat("я", 101),
	} {
		v, _ := url.ParseQuery(s)
		if _, err := Parse(v); err == nil {
			t.Errorf("%s: ожидалась ошибка", s)
		}
	}
}

func TestLikePattern(t *testing.T) {
	if got := LikePattern(`50%_off\`); got != `50\%\_off\\` {
		t.Fatalf("%q", got)
	}
}

func TestParseControlChars(t *testing.T) {
	for _, raw := range []string{"q=a%00b", "q=%0A", "q=a%0Db", "q=%09x", "q=%7F", "q=%C2%85", "genre=drama%00", "sort=new%00", "page=1%00", "q=%FF"} {
		v, err := url.ParseQuery(raw)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := Parse(v); err == nil {
			t.Errorf("%s: ожидалась ошибка", raw)
		}
	}
	if _, err := Parse(url.Values{"q": {"Фонарь после дождя"}}); err != nil {
		t.Fatal(err)
	}
}

func TestSearchPattern(t *testing.T) {
	for in, want := range map[string]string{
		"a":       `a%`,
		"аб":      `аб%`,
		"%":       `\%%`,
		"_x":      `\_x%`,
		"абв":     `%абв%`,
		"50%":     `%50\%%`,
		"Frieren": `%Frieren%`,
	} {
		if got := SearchPattern(in); got != want {
			t.Errorf("SearchPattern(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestAltSearchPattern(t *testing.T) {
	for in, want := range map[string]string{
		"S":       "%\nS%",
		"аб":      "%\nаб%",
		"_x":      "%\n\\_x%",
		"Spy":     `%Spy%`,
		"Frieren": `%Frieren%`,
	} {
		if got := AltSearchPattern(in); got != want {
			t.Errorf("AltSearchPattern(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestParseSortRating(t *testing.T) {
	q, err := Parse(url.Values{"sort": {"rating"}})
	if err != nil || q.Sort != SortRating {
		t.Fatalf("%+v %v", q, err)
	}
	if q.Values(1).Get("sort") != SortRating {
		t.Fatalf("sort=rating должен сохраняться в ссылках: %v", q.Values(1))
	}
	ApplySortFlag(&q, true, true)
	if q.Sort != SortRating {
		t.Fatal("при включённом флаге sort=rating не должны подменять")
	}
	ApplySortFlag(&q, false, true)
	if q.Sort != SortValues[0] {
		t.Fatalf("при выключенном флаге ожидали %q, получили %q", SortValues[0], q.Sort)
	}
	if q.Values(2).Get("sort") != "" {
		t.Fatalf("после подмены sort не должен попадать в ссылки: %v", q.Values(2))
	}
}

func TestParseSortPopular(t *testing.T) {
	q, err := Parse(url.Values{"sort": {"popular"}})
	if err != nil || q.Sort != SortPopular {
		t.Fatalf("%+v %v", q, err)
	}
	if q.Values(1).Get("sort") != SortPopular {
		t.Fatalf("sort=popular должен сохраняться в ссылках: %v", q.Values(1))
	}
	ApplySortFlag(&q, true, true)
	if q.Sort != SortPopular {
		t.Fatal("при включённом флаге sort=popular не должны подменять")
	}
	ApplySortFlag(&q, true, false)
	if q.Sort != SortValues[0] {
		t.Fatalf("при выключенном флаге ожидали %q, получили %q", SortValues[0], q.Sort)
	}
	if q.Values(2).Get("sort") != "" {
		t.Fatalf("после подмены sort не должен попадать в ссылки: %v", q.Values(2))
	}
}

func TestVisibleSorts(t *testing.T) {
	on := VisibleSorts(true, true)
	if len(on) != len(SortValues) || on[len(on)-1] != SortPopular {
		t.Fatalf("оба флага: %v", on)
	}
	off := VisibleSorts(false, false)
	for _, s := range off {
		if s == SortRating || s == SortPopular {
			t.Fatalf("без флагов лишний пункт %q: %v", s, off)
		}
	}
	if len(off) != len(SortValues)-2 {
		t.Fatalf("без флагов: %v", off)
	}
	onlyRating := VisibleSorts(true, false)
	if !containsStr(onlyRating, SortRating) || containsStr(onlyRating, SortPopular) {
		t.Fatalf("только ratings: %v", onlyRating)
	}
	onlyPopular := VisibleSorts(false, true)
	if containsStr(onlyPopular, SortRating) || !containsStr(onlyPopular, SortPopular) {
		t.Fatalf("только popular_sort: %v", onlyPopular)
	}
}

func containsStr(xs []string, v string) bool {
	for _, s := range xs {
		if s == v {
			return true
		}
	}
	return false
}

func TestParseMultiFilters(t *testing.T) {
	v, _ := url.ParseQuery("genre=drama&genre=comedy&genre=drama&exclude=slice-of-life&studio=madhouse&studio=bones&year_from=2010&year_to=2022&kind=tv&status=completed&sort=year&page=2")
	q, err := Parse(v)
	if err != nil {
		t.Fatal(err)
	}
	if q.Genre != "" || len(q.Genres) != 2 || q.Genres[0] != "drama" || q.Genres[1] != "comedy" {
		t.Fatalf("genres %+v Genre=%q", q.Genres, q.Genre)
	}
	if len(q.Exclude) != 1 || q.Exclude[0] != "slice-of-life" || len(q.Studios) != 2 || q.YearFrom != 2010 || q.YearTo != 2022 || q.Year != 0 {
		t.Fatalf("%+v", q)
	}
	enc := q.Values(3).Encode()
	for _, w := range []string{"genre=drama", "genre=comedy", "exclude=slice-of-life", "studio=madhouse", "studio=bones", "year_from=2010", "year_to=2022", "kind=tv", "status=completed", "sort=year", "page=3"} {
		if !strings.Contains(enc, w) {
			t.Errorf("Values: нет %q в %s", w, enc)
		}
	}
	if strings.Contains(enc, "year=2010") {
		t.Error("точный year не должен попадать в ссылку при диапазоне")
	}
}

func TestParseOpenYearRangeAndSingleGenre(t *testing.T) {
	q, err := Parse(url.Values{"genre": {"drama"}, "year_from": {"2015"}})
	if err != nil {
		t.Fatal(err)
	}
	if q.Genre != "drama" || q.YearFrom != 2015 || q.YearTo != 0 || q.Year != 0 {
		t.Fatalf("%+v", q)
	}
	if got := q.Values(1).Encode(); !strings.Contains(got, "genre=drama") || !strings.Contains(got, "year_from=2015") || strings.Contains(got, "year_to") {
		t.Fatalf("values %s", got)
	}
}

func TestParseFilterBad(t *testing.T) {
	parts := make([]string, 11)
	for i := range parts {
		parts[i] = "genre=g" + string(rune('a'+i))
	}
	for _, s := range []string{
		"genre=drama&exclude=drama",
		"year=2020&year_from=2010",
		"year=2020&year_to=2021",
		"year_from=2020&year_to=2010",
		"year_from=1949",
		"year_to=2101",
		"year_from=2020&year_from=2021",
		"studio=Drama",
		"studio=a--b",
		"exclude=../x",
		strings.Join(parts, "&"),
	} {
		v, _ := url.ParseQuery(s)
		if _, err := Parse(v); err == nil {
			t.Errorf("%s: ожидалась ошибка", s)
		}
	}
	// Ровно 10 уникальных — допустимо; пустые пропускаются.
	ten := make([]string, 10)
	for i := range ten {
		ten[i] = "g" + string(rune('a'+i))
	}
	q, err := Parse(url.Values{"genre": ten, "exclude": {""}, "studio": {"", "madhouse"}})
	if err != nil || len(q.Genres) != 10 || len(q.Studios) != 1 || q.Studios[0] != "madhouse" {
		t.Fatalf("%+v %v", q, err)
	}
}

func TestApplyFiltersFlag(t *testing.T) {
	q := Query{Genres: []string{"drama", "comedy"}, Exclude: []string{"sports"}, Studios: []string{"madhouse"}, YearFrom: 2010, YearTo: 2020, Kind: "tv", Status: "ongoing", Year: 0, Sort: "new", Page: 1}
	ApplyFiltersFlag(&q, true)
	if len(q.Genres) != 2 || q.Exclude[0] != "sports" || q.YearFrom != 2010 {
		t.Fatalf("флаг вкл не должен менять: %+v", q)
	}
	ApplyFiltersFlag(&q, false)
	if q.Genre != "drama" || len(q.Genres) != 1 || q.Genres[0] != "drama" || q.Exclude != nil || q.Studios != nil || q.YearFrom != 0 || q.YearTo != 0 || q.Kind != "tv" || q.Status != "ongoing" {
		t.Fatalf("флаг выкл: %+v", q)
	}
	enc := q.Values(2).Encode()
	for _, w := range []string{"exclude=", "studio=", "year_from=", "year_to=", "genre=comedy"} {
		if strings.Contains(enc, w) {
			t.Errorf("после выключения протекло %q в %s", w, enc)
		}
	}
	if !strings.Contains(enc, "genre=drama") || !strings.Contains(enc, "kind=tv") || !strings.Contains(enc, "status=ongoing") {
		t.Fatalf("одиночные фильтры должны остаться: %s", enc)
	}
}
