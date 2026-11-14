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

func (f fakeHome) Load(_ context.Context, _ string) (view.Home, error) { return f.h, f.err }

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
	New(d).ServeHTTP(rec, Adult(httptest.NewRequest(http.MethodGet, path, nil)))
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

// БД недоступна или схема не применена: пустая главная 200 без деталей, /readyz — 503.
func TestHomeLoadErrorRendersEmptyHome(t *testing.T) {
	d := Deps{Home: fakeHome{err: errors.New("pg: secret dsn")}, DB: fakeDB{errors.New("down")}}
	rec := get(t, d, "/")
	if rec.Code != http.StatusOK {
		t.Fatalf("code %d", rec.Code)
	}
	b := rec.Body.String()
	if strings.Contains(b, "secret") || !strings.Contains(b, "Каталог пока пуст") {
		t.Fatal("главная раскрывает детали или нет пустого состояния")
	}
	if c := get(t, d, "/readyz").Code; c != http.StatusServiceUnavailable {
		t.Fatalf("readyz %d", c)
	}
}

func TestHeadServedLikeGetWithoutBody(t *testing.T) {
	for _, p := range []string{"/", "/livez", "/static/placeholders/cover-01.svg"} {
		rec := httptest.NewRecorder()
		New(Deps{StaticDir: "../../web/static"}).ServeHTTP(rec, Adult(httptest.NewRequest(http.MethodHead, p, nil)))
		if rec.Code != http.StatusOK || rec.Body.Len() != 0 {
			t.Errorf("HEAD %s: code %d, body %d байт", p, rec.Code, rec.Body.Len())
		}
	}
	rec := httptest.NewRecorder()
	New(Deps{}).ServeHTTP(rec, Adult(httptest.NewRequest(http.MethodHead, "/nope", nil)))
	if rec.Code != http.StatusNotFound || rec.Body.Len() != 0 {
		t.Errorf("HEAD /nope: code %d, body %d", rec.Code, rec.Body.Len())
	}
}

func Test404Page(t *testing.T) {
	rec := get(t, Deps{}, "/anime/does-not-exist")
	if rec.Code != http.StatusNotFound || !strings.Contains(rec.Body.String(), "Страница не найдена") {
		t.Fatalf("code %d", rec.Code)
	}
}
