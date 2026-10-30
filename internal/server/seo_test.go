package server

import (
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
)

var (
	reTitle = regexp.MustCompile(`<title>([^<]+)</title>`)
	reDesc  = regexp.MustCompile(`<meta name="description" content="([^"]+)"`)
)

// Каждая HTML-страница: lang=ru, viewport, непустые title и meta description (≤160 символов), favicon.
// Индексация закрыта везде, кроме /help, /privacy, /terms (ADR 0001) — это тоже проверяется.
func TestPagesHaveSEOBasics(t *testing.T) {
	d := deps()
	d.Home = nil
	ageRec := httptest.NewRecorder()
	New(d).ServeHTTP(ageRec, httptest.NewRequest(http.MethodGet, "/age", nil))
	pages := map[string]string{"/age": ageRec.Body.String()}
	for _, p := range []string{"/", "/catalog", "/genres", "/genres/drama", "/years/2021", "/anime/lantern", "/anime/solo",
		"/anime/lantern/episodes/1", "/help", "/privacy", "/terms", "/search?q=фон", "/anime/no-such"} {
		pages[p] = req(t, d, http.MethodGet, p).Body.String()
	}
	descs := map[string]string{}
	for p, b := range pages {
		if !strings.Contains(b, `<html lang="ru">`) || !strings.Contains(b, `name="viewport"`) {
			t.Errorf("%s: нет lang=ru или viewport", p)
		}
		if m := reTitle.FindStringSubmatch(b); m == nil || strings.TrimSpace(m[1]) == "" {
			t.Errorf("%s: нет title", p)
		}
		m := reDesc.FindStringSubmatch(b)
		if m == nil || len([]rune(m[1])) < 50 || len([]rune(m[1])) > 160+20 { // +запас на HTML-экранирование
			t.Errorf("%s: meta description %q", p, m)
		} else {
			descs[p] = m[1]
		}
		if !strings.Contains(b, `rel="icon"`) {
			t.Errorf("%s: нет favicon", p)
		}
		indexable := p == "/help" || p == "/privacy" || p == "/terms"
		if noindex := strings.Contains(b, `content="noindex, nofollow"`); noindex == indexable {
			t.Errorf("%s: noindex=%v, индексируемая=%v", p, noindex, indexable)
		}
	}
	if descs["/help"] == descs["/terms"] || descs["/help"] == descs["/catalog"] {
		t.Error("описания индексируемых страниц должны различаться")
	}
}
