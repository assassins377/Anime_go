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
	for _, s := range []string{"/articles", "/login", "/feedback", "/en\"", "★"} {
		if strings.Contains(off, s) {
			t.Errorf("при выключенных флагах в HTML есть %q", s)
		}
	}
	on := render(t, view.Flags{Articles: true, AuthUI: true, Feedback: true, I18nEN: true})
	for _, s := range []string{"/articles", "/login", "/feedback"} {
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
