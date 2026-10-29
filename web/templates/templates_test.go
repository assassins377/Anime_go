package templates

import (
	"bytes"
	"context"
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
