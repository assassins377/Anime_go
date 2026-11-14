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
		"kind=special", "sort=popular", "sort=trending",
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
	ApplySortFlag(&q, true)
	if q.Sort != SortRating {
		t.Fatal("при включённом флаге sort=rating не должны подменять")
	}
	ApplySortFlag(&q, false)
	if q.Sort != SortValues[0] {
		t.Fatalf("при выключенном флаге ожидали %q, получили %q", SortValues[0], q.Sort)
	}
	if q.Values(2).Get("sort") != "" {
		t.Fatalf("после подмены sort не должен попадать в ссылки: %v", q.Values(2))
	}
}

func TestVisibleSorts(t *testing.T) {
	on := VisibleSorts(true)
	if len(on) != len(SortValues) || on[len(on)-1] != SortRating {
		t.Fatalf("флаг вкл: %v", on)
	}
	off := VisibleSorts(false)
	for _, s := range off {
		if s == SortRating {
			t.Fatal("при выключенном флаге «По оценкам» не должно быть в списке")
		}
	}
	if len(off) != len(SortValues)-1 {
		t.Fatalf("флаг выкл: %v", off)
	}
}
