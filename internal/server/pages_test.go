package server

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"strings"
	"syscall"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"

	"goanime/internal/catalog"
	"goanime/web/view"
)

// fakePages: "lantern" опубликован (эпизоды 1–2), "draft-x" — черновик (как и несуществующие → ErrNotFound).
type fakePages struct{ err error }

func (f fakePages) Anime(_ context.Context, slug string) (view.AnimePage, error) {
	if f.err != nil {
		return view.AnimePage{}, f.err
	}
	if slug == "solo" { // без связанных тайтлов и статуса — блоки скрыты
		return view.AnimePage{Slug: "solo", Title: "Соло", KindLabel: "Фильм", Year: 2020, AgeRating: "16+", CoverURL: view.CoverURL(2)}, nil
	}
	if slug != "lantern" {
		return view.AnimePage{}, catalog.ErrNotFound
	}
	return view.AnimePage{ID: 1, Slug: "lantern", Title: "Фонарь <i>", AltTitles: []string{"Lantern <i>", "Tōrō"}, KindLabel: "OVA", Year: 2021, AgeRating: "18+", CoverURL: view.CoverURL(1),
		Genres: []view.Named{{Slug: "drama", Name: "Драма"}}, Episodes: []view.EpisodeRef{{Number: 1, URL: "/anime/lantern/episodes/1"},
			{Number: 2, Title: "Огни <i>", Date: "02.01.2026", URL: "/anime/lantern/episodes/2"}},
		Status: "ongoing", StatusLabel: "Выходит", Related: []view.Card{{Slug: "lantern-2", Title: "Фонарь 2 <i>", KindLabel: "ТВ-сериал", Year: 2022,
			AgeRating: "18+", Status: "announced", StatusLabel: "Анонсировано", CoverURL: view.CoverURL(2), Badge: "Сиквел"}}}, nil
}

func (f fakePages) Episode(_ context.Context, slug string, n int) (view.EpisodePage, error) {
	if slug != "lantern" || n > 3 {
		return view.EpisodePage{}, catalog.ErrNotFound
	}
	return view.EpisodePage{ID: int64(n), AnimeSlug: slug, AnimeTitle: "Фонарь", CoverURL: view.CoverURL(1), Number: n, Next: "/anime/lantern/episodes/2"}, nil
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
		{"/anime/lantern/episodes/1", 200, `href="/anime/lantern#episodes">Все серии</a>`},
		{"/anime/lantern/episodes/4", 404, ""},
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
		{"/privacy", 200, "не проверен юристом"},
		{"/terms", 200, "не проверен юристом"},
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

// Страница тайтла: «Другие названия» (экранированы), сетка серий с подписью для экранного диктора.
func TestAnimeAltTitlesAndEpisodeGrid(t *testing.T) {
	b := req(t, deps(), http.MethodGet, "/anime/lantern").Body.String()
	for _, w := range []string{
		`<span>Другие названия:</span> Lantern &lt;i&gt; · Tōrō`,
		`<ol class="ep-grid">`,
		`<a href="/anime/lantern/episodes/1" aria-label="1 серия" title="1 серия">1</a>`,
		`aria-label="2 серия: Огни &lt;i&gt;" title="2 серия: Огни &lt;i&gt; · 02.01.2026">2</a>`,
		`id="episodes"`,
	} {
		if !strings.Contains(b, w) {
			t.Errorf("нет %q", w)
		}
	}
	if strings.Contains(b, "ep-list") {
		t.Error("старый построчный список серий")
	}
}

// Страница серии: хлебные крошки, обложка, «Все серии», без обещаний о видео.
func TestEpisodePageLayout(t *testing.T) {
	b := req(t, deps(), http.MethodGet, "/anime/lantern/episodes/1").Body.String()
	for _, w := range []string{`<a href="/anime/lantern">Фонарь</a> / <span aria-current="page">1 серия</span>`,
		`<img src="/static/placeholders/cover-02.svg" alt=""`, `rel="next">Следующая →</a>`} {
		if !strings.Contains(b, w) {
			t.Errorf("нет %q", w)
		}
	}
	for _, no := range []string{"появится", "следующих этапах", "Опубликовано:"} {
		if strings.Contains(b, no) {
			t.Errorf("лишнее %q", no)
		}
	}
}

// Контакт владельца (APP_CONTACT_EMAIL) — на всех юр. страницах, если задан; без него — ни строки, ни обещаний.
func TestLegalContact(t *testing.T) {
	for _, p := range []string{"/help", "/privacy", "/terms"} {
		b := req(t, deps(), http.MethodGet, p).Body.String()
		if strings.Contains(b, "mailto:") || strings.Contains(b, "Контакт владельца") || strings.Contains(b, "будет указан") {
			t.Errorf("%s без APP_CONTACT_EMAIL: контакт или обещание в тексте", p)
		}
		d := deps()
		d.ContactEmail = "owner@example.org"
		b = req(t, d, http.MethodGet, p).Body.String()
		if !strings.Contains(b, `href="mailto:owner@example.org"`) || !strings.Contains(b, ">owner@example.org</a>") {
			t.Errorf("%s: нет ссылки на контакт владельца", p)
		}
	}
	priv := req(t, deps(), http.MethodGet, "/privacy").Body.String()
	for _, w := range []string{"IP-адрес", "не дольше 15 дней", "https://db-ip.com", "Сервер периодически скачивает"} {
		if !strings.Contains(priv, w) {
			t.Errorf("/privacy: нет %q (журналы, срок, локальная GeoIP, атрибуция DB-IP)", w)
		}
	}
	if help := req(t, deps(), http.MethodGet, "/help").Body.String(); !strings.Contains(help, "https://db-ip.com") {
		t.Error("/help: нет атрибуции DB-IP")
	}
}

func TestPagesDBError500(t *testing.T) {
	rec := req(t, Deps{Pages: fakePages{err: errors.New("pg secret")}}, http.MethodGet, "/anime/lantern")
	if rec.Code != 500 || strings.Contains(rec.Body.String(), "secret") {
		t.Fatalf("%d", rec.Code)
	}
}

type unavailablePages struct{}

func (unavailablePages) Anime(context.Context, string) (view.AnimePage, error) {
	return view.AnimePage{}, &net.OpError{Op: "dial", Net: "tcp", Err: syscall.ECONNREFUSED}
}
func (unavailablePages) Episode(context.Context, string, int) (view.EpisodePage, error) {
	return view.EpisodePage{}, fmt.Errorf("query: %w", context.DeadlineExceeded)
}
func (unavailablePages) Genres(context.Context) ([]view.Facet, error) {
	return nil, &pgconn.PgError{Code: "57P03"}
}
func (unavailablePages) GenreName(context.Context, string) (string, error) {
	return "", &net.OpError{Op: "dial", Err: syscall.ECONNREFUSED}
}

func TestDBUnavailable503(t *testing.T) {
	d := Deps{Pages: unavailablePages{}, Catalog: fakeCatalog{err: &net.OpError{Op: "dial", Err: syscall.ECONNREFUSED}}, Home: fakeHome{err: &net.OpError{Op: "dial", Err: syscall.ECONNREFUSED}}}
	for _, p := range []string{"/catalog", "/search?q=a", "/genres", "/genres/drama", "/years/2021", "/anime/lantern", "/anime/lantern/episodes/1"} {
		rec := req(t, d, http.MethodGet, p)
		if rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Retry-After") != RetryAfterSeconds ||
			!strings.Contains(rec.Body.String(), "временно недоступен") || strings.Contains(rec.Body.String(), "dial") {
			t.Errorf("%s: %d Retry-After=%q", p, rec.Code, rec.Header().Get("Retry-After"))
		}
	}
	if c := req(t, d, http.MethodGet, "/").Code; c != 200 {
		t.Errorf("главная при недоступной БД: %d, ждали 200 (пустая)", c)
	}
	// Ошибка запроса (не соединения) остаётся 500.
	if c := req(t, Deps{Pages: fakePages{err: &pgconn.PgError{Code: "42P01"}}}, http.MethodGet, "/anime/lantern").Code; c != 500 {
		t.Errorf("ошибка SQL: %d, ждали 500", c)
	}
}

// Срок cookie подтверждения возраста на /privacy и /terms равен AgeMaxAge (docs/legal/privacy-terms-sync.md).
func TestLegalAgeCookieTTLMatches(t *testing.T) {
	days := fmt.Sprintf("%d суток", int(AgeMaxAge.Hours()/24))
	for _, p := range []string{"/privacy", "/terms"} {
		if b := req(t, deps(), http.MethodGet, p).Body.String(); !strings.Contains(b, days) {
			t.Errorf("%s: нет срока cookie возраста %q", p, days)
		}
	}
}

// Оглавление и якоря: переход по #id работает, на английском выводится пометка о русском тексте.
func TestLegalAnchorsAndEnglishNote(t *testing.T) {
	b := req(t, deps(), http.MethodGet, "/privacy").Body.String()
	for _, w := range []string{`class="legal-toc"`, `href="#cookies"`, `id="cookies"`, `lang="ru"`} {
		if !strings.Contains(b, w) {
			t.Errorf("/privacy: нет %q", w)
		}
	}
	if strings.Contains(b, "only in Russian") {
		t.Error("/privacy на русском: лишняя английская пометка")
	}
}
