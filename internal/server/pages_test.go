package server

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"

	"goanime/internal/catalog"
	"goanime/web/view"
)

// fakePages: "lantern" опубликован (эпизоды 1–2), "draft-x" — черновик (как и несуществующие → ErrNotFound).
type fakePages struct{ err error }

func (f fakePages) Anime(_ context.Context, slug string) (view.AnimePage, error) {
	if f.err != nil {
		return view.AnimePage{}, f.err
	}
	if slug != "lantern" {
		return view.AnimePage{}, catalog.ErrNotFound
	}
	return view.AnimePage{Slug: "lantern", Title: "Фонарь <i>", KindLabel: "OVA", Year: 2021, AgeRating: "18+", CoverURL: view.CoverURL(1),
		Genres: []view.Named{{Slug: "drama", Name: "Драма"}}, Episodes: []view.EpisodeRef{{Number: 1, URL: "/anime/lantern/episodes/1"}}}, nil
}

func (f fakePages) Episode(_ context.Context, slug string, n int) (view.EpisodePage, error) {
	if slug != "lantern" || n > 2 {
		return view.EpisodePage{}, catalog.ErrNotFound
	}
	return view.EpisodePage{AnimeSlug: slug, AnimeTitle: "Фонарь", Number: n, Next: "/anime/lantern/episodes/2"}, nil
}

func (f fakePages) Genres(context.Context) ([]view.Facet, error) {
	return []view.Facet{{Label: "Драма", URL: "/genres/drama", Count: 4}}, f.err
}

func (f fakePages) GenreName(_ context.Context, slug string) (string, error) {
	if slug != "drama" {
		return "", catalog.ErrNotFound
	}
	return "Драма", nil
}

func deps() Deps { return Deps{Pages: fakePages{}, Catalog: fakeCatalog{total: 1}} }

func TestPagesStates(t *testing.T) {
	notFoundBody := req(t, deps(), http.MethodGet, "/anime/no-such").Body.String()
	cases := []struct {
		path string
		code int
		want string
	}{
		{"/anime/lantern", 200, "Эпизоды"},
		{"/anime/draft-x", 404, ""},
		{"/anime/no-such", 404, ""},
		{"/anime/BAD_slug", 404, ""},
		{"/anime/lantern/episodes/1", 200, "только сведения об эпизоде"},
		{"/anime/lantern/episodes/3", 404, ""},
		{"/anime/draft-x/episodes/1", 404, ""},
		{"/anime/lantern/episodes/01", 404, ""},
		{"/anime/lantern/episodes/abc", 404, ""},
		{"/anime/lantern/episodes/0", 404, ""},
		{"/genres", 200, "/genres/drama"},
		{"/genres/drama", 200, "Жанр: Драма"},
		{"/genres/no-such", 404, ""},
		{"/genres/Bad!", 404, ""},
		{"/genres/drama?page=501", 400, ""},
		{"/years/2021", 200, "Аниме 2021 года"},
		{"/years/1800", 404, ""},
		{"/years/20x1", 404, ""},
		{"/help", 200, "Черновик"},
		{"/privacy", 200, "юридической проверки"},
		{"/terms", 200, "Черновик"},
	}
	for _, c := range cases {
		rec := req(t, deps(), http.MethodGet, c.path)
		if rec.Code != c.code {
			t.Errorf("%s: %d, ждали %d", c.path, rec.Code, c.code)
			continue
		}
		b := rec.Body.String()
		if c.want != "" && !strings.Contains(b, c.want) {
			t.Errorf("%s: нет %q", c.path, c.want)
		}
		if c.code == 404 && strings.HasPrefix(c.path, "/anime/") && b != notFoundBody {
			t.Errorf("%s: тело 404 отличается — черновик отличим от отсутствующего", c.path)
		}
		if strings.Contains(b, "<i>") || strings.Contains(b, "★") || strings.Contains(b, "<video") {
			t.Errorf("%s: неэкранированный текст, оценки или видео", c.path)
		}
		if h := req(t, deps(), http.MethodHead, c.path); h.Code != c.code || h.Body.Len() != 0 {
			t.Errorf("HEAD %s: %d len %d", c.path, h.Code, h.Body.Len())
		}
	}
}

func TestPagesDBError500(t *testing.T) {
	rec := req(t, Deps{Pages: fakePages{err: errors.New("pg secret")}}, http.MethodGet, "/anime/lantern")
	if rec.Code != 500 || strings.Contains(rec.Body.String(), "secret") {
		t.Fatalf("%d", rec.Code)
	}
}
