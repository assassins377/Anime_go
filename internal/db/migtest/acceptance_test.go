package migtest

// Приёмка L1 (срез 9): обход всего реестра docs/route-matrix.md на реальной БД с seed.

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	dbfiles "goanime/db"
	"goanime/internal/catalog"
	"goanime/internal/db"
	"goanime/internal/feed"
	"goanime/internal/feedback"
	"goanime/internal/flags"
	"goanime/internal/home"
	"goanime/internal/server"
)

type sample struct {
	path  string
	code  int    // с cookie подтверждения возраста
	state string // published | draft | missing | bad | static
}

// samples — пути для каждой строки реестра со статусом «есть». Строка без примеров ломает тест.
var samples = map[string][]sample{
	"GET /livez":           {{"/livez", 200, "static"}},
	"GET /readyz":          {{"/readyz", 200, "static"}},
	"GET /static*":         {{"/static/app.css", 200, "static"}, {"/static/placeholders/cover-01.svg", 200, "static"}, {"/static/nope.css", 404, "missing"}},
	"GET /media/posters/*": {{"/media/posters/frieren.webp", 404, "missing"}, {"/media/posters/..%2Fx.webp", 404, "missing"}}, // без APP_POSTERS_DIR; выдача и барьер — internal/server/media_test.go
	"GET /media/avatars/*": {{"/media/avatars/0123456789abcdef0123456789abcdef.webp", 404, "missing"}, {"/media/avatars/..%2Fx.webp", 404, "missing"}},
	"GET /media/frames/*":  {{"/media/frames/aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa.webp", 404, "missing"}, {"/media/frames/..%2Fx.webp", 404, "missing"}},
	"GET /feed":            {{"/feed", 200, "published"}, {"/feed?kind=comments&page=2", 200, "published"}, {"/feed?kind=users", 400, "bad"}, {"/feed?page=0", 400, "bad"}},
	"GET /u/{code}":        {{"/u/0123456789abcdef0123456789abcdef", 404, "missing"}, {"/u/not-a-code", 404, "bad"}},
	"GET /":                {{"/", 200, "published"}},
	"GET /age":             {{"/age", 200, "static"}},
	"POST /age":            {}, // поток подтверждения и CSRF — internal/server/age_test.go
	"GET /catalog":         {{"/catalog", 200, "published"}, {"/catalog?kind=ova&sort=title", 200, "published"}, {"/catalog?status=announced", 200, "published"}, {"/catalog?status=finished", 400, "bad"}, {"/catalog?page=501", 400, "bad"}},
	"GET /search":          {{"/search?q=%D1%84%D0%BE%D0%BD%D0%B0%D1%80%D1%8C", 200, "published"}, {"/search?q=draft", 200, "draft"}, {"/search", 200, "static"}},
	"GET /genres":          {{"/genres", 200, "published"}},
	"GET /genres/{slug}":   {{"/genres/drama", 200, "published"}, {"/genres/no-such", 404, "missing"}, {"/genres/BAD!", 404, "bad"}},
	"GET /years/{year}":    {{"/years/2016", 200, "published"}, {"/years/2099", 200, "missing"}, {"/years/1800", 404, "bad"}},
	"GET /anime/{slug}": {
		{"/anime/fullmetal-alchemist-brotherhood", 200, "published"}, {"/anime/draft-unreleased-one", 404, "draft"},
		{"/anime/no-such", 404, "missing"}, {"/anime/BAD_slug", 404, "bad"},
	},
	"GET /anime/{slug}/episodes/{n}": {
		{"/anime/fullmetal-alchemist-brotherhood/episodes/1", 200, "published"}, {"/anime/draft-unreleased-one/episodes/1", 404, "draft"},
		{"/anime/fullmetal-alchemist-brotherhood/episodes/9999", 404, "missing"}, {"/anime/fullmetal-alchemist-brotherhood/episodes/x", 404, "bad"},
	},
	"GET /help":                 {{"/help", 200, "static"}},
	"GET /privacy":              {{"/privacy", 200, "static"}},
	"GET /terms":                {{"/terms", 200, "static"}},
	"GET /robots.txt":           {{"/robots.txt", 200, "static"}},
	"GET /sitemap.xml":          {{"/sitemap.xml", 200, "static"}},
	"GET /manifest.webmanifest": {{"/manifest.webmanifest", 200, "static"}},
	"GET /sw.js":                {{"/sw.js", 200, "static"}},
	"GET /offline":              {{"/offline", 200, "static"}, {"/offline?hl=en", 200, "static"}},
	"GET /feedback":             {{"/feedback", 200, "static"}},
	"POST /feedback":            {}, // CSRF, лимит и приём — internal/server/feedback_test.go
	"GET /lang":                 {{"/lang", http.StatusSeeOther, "static"}, {"/lang?lang=en&next=/catalog", http.StatusSeeOther, "static"}},
	"POST /lang":                {}, // cookie и SafeNext — internal/server/i18n_test.go
	"POST /views/{episode}":     {}, // маяк, Origin и права — internal/server/views_test.go, internal/db/migtest/views_test.go
}

const root = "../../../"

var exempt = map[string]bool{"/livez": true, "/readyz": true, "/age": true, "/lang": true, "/help": true, "/privacy": true, "/terms": true, "/robots.txt": true, "/sitemap.xml": true,
	"/sw.js": true, "/manifest.webmanifest": true, "/offline": true}

// Элементы выше текущего среза (матрица 1.3) и признаки черновиков, которых не должно быть ни на одной странице.
// Состав зависит от включённых флагов в config/flags.yaml (исключения ADR 0032/0033).
func forbiddenFor(fl flags.File) []string {
	out := []string{`href="/login`, `href="/top`, `href="/admin`, `href="/en`,
		"draft-unreleased", "Черновик:", "<video", "/media/hls"}
	if !fl.Enabled("articles") {
		out = append(out, "Статьи", `href="/articles`)
	}
	if !fl.Enabled("auth_ui") {
		out = append(out, "Войти")
	}
	if !fl.Enabled("feedback") {
		out = append(out, "Обратная связь", `href="/feedback`)
	}
	if !fl.Enabled("ratings") {
		out = append(out, "Топ по оценкам", "★")
	}
	return out
}

func registry(t *testing.T) []string {
	b, err := os.ReadFile(root + "docs/route-matrix.md")
	if err != nil {
		t.Fatal(err)
	}
	s := string(b)
	s = s[strings.Index(s, "## Реестр"):]
	s = s[:strings.Index(s[3:], "\n## ")+3]
	row := regexp.MustCompile("(?m)^\\| `([^`]+)` \\| ([A-Z]+) \\|.*\\| есть \\|$")
	var out []string
	for _, m := range row.FindAllStringSubmatch(s, -1) {
		out = append(out, m[2]+" "+m[1])
	}
	return out
}

func TestL1AcceptanceWalk(t *testing.T) {
	url := tempDB(t)
	ctx := context.Background()
	p, _ := provider(t, url)
	if _, err := p.Up(ctx); err != nil {
		t.Fatal(err)
	}
	pool, err := pgxpool.New(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	if _, err := pool.Exec(ctx, dbfiles.Seed); err != nil {
		t.Fatal(err)
	}
	fl, err := flags.Load(root + "config/flags.yaml")
	if err != nil {
		t.Fatal(err)
	}
	q := db.New(pool)
	h := server.New(server.Deps{DB: pool, Home: home.Service{Q: q}, Catalog: catalog.Service{Q: q}, Pages: catalog.Service{Q: q},
		Flags: fl, Feedback: feedback.Service{DB: pool}, StaticDir: root + "web/static", BaseURL: "https://example.org",
		Feed: feed.Service{DB: pool}})
	do := func(method, path string, adult bool) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, nil)
		if adult {
			r = server.Adult(r)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, r)
		return rec
	}

	reg := registry(t)
	if len(reg) < 15 {
		t.Fatalf("реестр: %d строк «есть»", len(reg))
	}
	var notFound string
	for _, key := range reg {
		ss, ok := samples[key]
		if !ok {
			t.Errorf("%s: в реестре «есть», но нет примеров для приёмочного обхода", key)
			continue
		}
		for _, s := range ss {
			rec := do(http.MethodGet, s.path, true)
			if rec.Code != s.code {
				t.Errorf("GET %s (%s): %d, ждали %d", s.path, s.state, rec.Code, s.code)
				continue
			}
			body := rec.Body.String()
			if rec.Code == 404 && strings.HasPrefix(s.path, "/anime/") {
				if notFound == "" {
					notFound = body
				} else if body != notFound {
					t.Errorf("%s: тело 404 отличается (черновик различим)", s.path)
				}
			}
			for _, f := range forbiddenFor(fl) {
				if strings.Contains(body, f) {
					t.Errorf("GET %s: найдено %q", s.path, f)
				}
			}
			for _, k := range []string{"Content-Security-Policy", "X-Content-Type-Options", "X-Frame-Options"} {
				if rec.Header().Get(k) == "" {
					t.Errorf("GET %s: нет %s", s.path, k)
				}
			}
			if hd := do(http.MethodHead, s.path, true); hd.Code != s.code || hd.Body.Len() != 0 {
				t.Errorf("HEAD %s: %d len %d", s.path, hd.Code, hd.Body.Len())
			}
			path := strings.SplitN(s.path, "?", 2)[0]
			anon := do(http.MethodGet, s.path, false)
			gated := !exempt[path] && !strings.HasPrefix(path, "/static/")
			media := strings.HasPrefix(path, "/media/") // закрытые ресурсы: не-переход без cookie → 403 (ADR 0001)
			if gated && media && anon.Code != http.StatusForbidden {
				t.Errorf("без cookie %s: %d, ждали 403", s.path, anon.Code)
			}
			if gated && !media && (anon.Code != http.StatusSeeOther || !strings.HasPrefix(anon.Header().Get("Location"), "/age?next=")) {
				t.Errorf("без cookie %s: %d %q", s.path, anon.Code, anon.Header().Get("Location"))
			}
			if !gated && anon.Code != s.code {
				t.Errorf("без cookie (вне барьера) %s: %d, ждали %d", s.path, anon.Code, s.code)
			}
			if gated && strings.Contains(anon.Body.String(), "Стальной") {
				t.Errorf("без cookie %s: контент каталога до подтверждения", s.path)
			}
		}
	}

	// Счётчики жанров/годов/типов считают только опубликованное.
	var pubLinks, pubYears int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM anime_genres ag JOIN anime a ON a.id = ag.anime_id WHERE a.status = 'published'`).Scan(&pubLinks); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM anime WHERE status = 'published'`).Scan(&pubYears); err != nil {
		t.Fatal(err)
	}
	gs, _ := q.ListGenresWithCounts(ctx)
	sum := 0
	for _, g := range gs {
		sum += int(g.AnimeCount)
	}
	if sum != pubLinks {
		t.Errorf("сумма счётчиков жанров %d, опубликованных связей %d", sum, pubLinks)
	}
	ys, _ := q.ListYearsWithCounts(ctx)
	sum = 0
	for _, y := range ys {
		sum += int(y.AnimeCount)
	}
	if sum != pubYears {
		t.Errorf("сумма счётчиков годов %d, опубликованных %d", sum, pubYears)
	}
	// Каталог: ровно опубликованные, черновиков нет на всех страницах выдачи.
	if b := do(http.MethodGet, "/catalog", true).Body.String(); !strings.Contains(b, "Найдено: 30") {
		t.Error("каталог: ожидалось 30 опубликованных")
	}
	if b := do(http.MethodGet, "/sitemap.xml", false).Body.String(); strings.Contains(b, "/anime/") || strings.Contains(b, "draft") {
		t.Error("sitemap содержит тайтлы или черновики")
	}
	// Скрытые маршруты (уровень/флаг выше включённого) не зарегистрированы: 404 с cookie.
	// /login и /admin здесь 404, потому что APP_ADMIN в этом обходе выключен (staging).
	hidden := []string{"/login", "/admin", "/admin/anime", "/articles", "/top", "/en", "/media/hls/x.m3u8"}
	if !fl.Enabled("feedback") {
		hidden = append(hidden, "/feedback")
	}
	for _, p := range hidden {
		if c := do(http.MethodGet, p, true).Code; c != 404 {
			t.Errorf("скрытый маршрут %s: %d", p, c)
		}
	}
}
