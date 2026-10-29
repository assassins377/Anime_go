package server

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"goanime/web/view"
)

type fakeHome struct {
	h   view.Home
	err error
}

func (f fakeHome) Load(context.Context) (view.Home, error) { return f.h, f.err }

func sample() view.Home {
	return view.Home{
		LatestEpisodes: []view.EpisodeItem{{AnimeSlug: "lantern", AnimeTitle: "Фонарь <script>", Number: 3, Date: "01.10.2026"}},
		Featured:       []view.Card{{Slug: "lantern", Title: "Фонарь", KindLabel: "OVA", Year: 2021, AgeRating: "18+", CoverURL: view.CoverURL(1), Badge: "ТОП-1"}},
		NewInCatalog:   []view.Card{{Slug: "orbit", Title: "Орбита", KindLabel: "ТВ-сериал", Year: 2025, AgeRating: "18+", CoverURL: view.CoverURL(2)}},
		Genres:         []view.Facet{{Label: "Драма", URL: "/genres/drama", Count: 4}},
	}
}

func get(t *testing.T, d Deps, path string) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	New(d).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
	return rec
}

func TestHomeRendersSections(t *testing.T) {
	rec := get(t, Deps{Home: fakeHome{h: sample()}}, "/")
	if rec.Code != http.StatusOK {
		t.Fatalf("code %d", rec.Code)
	}
	b := rec.Body.String()
	for _, want := range []string{"Последние серии", "Подборка", "Новые в каталоге", "Жанры", "/anime/lantern/episodes/3", "/static/placeholders/cover-02.svg", "ТОП-1", "Орбита"} {
		if !strings.Contains(b, want) {
			t.Errorf("нет %q", want)
		}
	}
	if strings.Contains(b, "<script>") {
		t.Error("пользовательские данные не экранированы")
	}
}

func TestHomeLoadErrorIs500WithoutDetails(t *testing.T) {
	rec := get(t, Deps{Home: fakeHome{err: errors.New("pg: secret dsn")}}, "/")
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("code %d", rec.Code)
	}
	if strings.Contains(rec.Body.String(), "secret") || !strings.Contains(rec.Body.String(), "Ошибка сервера") {
		t.Fatal("500 раскрывает детали или не HTML")
	}
}

func Test404Page(t *testing.T) {
	rec := get(t, Deps{}, "/anime/does-not-exist")
	if rec.Code != http.StatusNotFound || !strings.Contains(rec.Body.String(), "Страница не найдена") {
		t.Fatalf("code %d", rec.Code)
	}
}
