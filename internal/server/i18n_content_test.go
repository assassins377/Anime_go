package server

import (
	"net/http"
	"strings"
	"testing"

	"goanime/internal/flags"
	"goanime/internal/i18n"
)

func TestFeedbackValidationEnglish(t *testing.T) {
	fb := newFakeFeedback()
	c, _ := newAdminClientWith(t, true, func(d *Deps) {
		d.Admin, d.AdminCatalog, d.AdminMedia, d.AdminRights = nil, nil, nil, nil
		d.Flags = flags.File{CurrentLevel: "L1", Flags: map[string]flags.Flag{
			"feedback": {Default: true},
			"i18n_en":  {Level: "L4", Default: true, Exception: "docs/adr/0039-i18n-en-flag-exception.md", ExceptionUntil: "2027-02-11"},
		}}
		d.Feedback = fb
	})
	c.cookies[i18n.CookieName] = &http.Cookie{Name: i18n.CookieName, Value: "en"}
	g := c.get("/feedback")
	if g.Code != http.StatusOK || !strings.Contains(g.Body.String(), `lang="en"`) {
		t.Fatalf("форма en: %d", g.Code)
	}
	tok := csrfFrom(t, g.Body.String())
	f := feedbackForm(tok)
	f.Set("category", "admin")
	r := c.post("/feedback", f, nil)
	b := r.Body.String()
	if r.Code != http.StatusUnprocessableEntity || !strings.Contains(b, "Choose a category") {
		t.Fatalf("en error: %d %s", r.Code, b[:min(600, len(b))])
	}
	if strings.Contains(b, "Выберите категорию") {
		t.Fatal("ошибка осталась на русском")
	}
}

func TestContentFlagOffKeepsRussianNames(t *testing.T) {
	d := deps()
	d.Flags = flags.File{CurrentLevel: "L1", Flags: map[string]flags.Flag{
		"i18n_en": {Level: "L4", Default: true, Exception: "docs/adr/0039-i18n-en-flag-exception.md", ExceptionUntil: "2027-02-11"},
		// i18n_en_content выключен: UI на английском, контент фейковых страниц остаётся как в fakePages (русский).
	}}
	rec := reqLang(t, d, http.MethodGet, "/genres", "en")
	b := rec.Body.String()
	if rec.Code != 200 || !strings.Contains(b, `<html lang="en">`) {
		t.Fatalf("ui: %d", rec.Code)
	}
	if !strings.Contains(b, "Драма") {
		t.Fatal("при выключенном флаге контента жанр должен остаться русским")
	}
}
