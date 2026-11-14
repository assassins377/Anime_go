// Package policy содержит сквозные проверки правил спецификации.
package policy

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"

	"goanime/internal/catalog"
	"goanime/internal/flags"
	"goanime/internal/server"
	"goanime/web/view"
)

// fixture — главная с карточками во всех блоках, чтобы проверка видела реальную разметку карточек.
type fixture struct{}

func (fixture) Load(context.Context, string) (view.Home, error) {
	c := view.Card{Slug: "orbit", Title: "Орбита", KindLabel: "ТВ-сериал", Year: 2025, AgeRating: "18+", CoverURL: view.CoverURL(1)}
	f := c
	f.Badge = "ТОП-1"
	return view.Home{
		LatestEpisodes: []view.EpisodeItem{{AnimeSlug: "orbit", AnimeTitle: "Орбита", Number: 1, Date: "01.10.2026", DateISO: "2026-10-01"}},
		Featured:       []view.Card{f},
		NewInCatalog:   []view.Card{c, c},
		Genres:         []view.Facet{{Label: "Драма", URL: "/genres/drama", Count: 1}},
		Years:          []view.Facet{{Label: "2025", URL: "/years/2025", Count: 1}},
		Kinds:          []view.Facet{{Label: "ТВ-сериал", URL: "/catalog?kind=tv", Count: 1}},
	}, nil
}

const root = "../../"

// Флаги уровней выше текущего (матрица 1.3) выключены, и каждый флаг матрицы есть в config/flags.yaml.
func TestHigherLevelFlagsDisabled(t *testing.T) {
	f, err := flags.Load(root + "config/flags.yaml")
	if err != nil {
		t.Fatal(err)
	}
	for name, fl := range f.Flags {
		if !fl.Default || !f.AboveLevel(name) {
			continue
		}
		// Исключение по docs/spec/rules.md: письменное, со всеми обязательными частями и не просроченное.
		if fl.Exception == "" {
			t.Errorf("флаг %s уровня %s включён при текущем %s", name, fl.Level, f.CurrentLevel)
			continue
		}
		checkException(t, name, fl)
	}
	md, err := os.ReadFile(root + "docs/spec/matrix-1.3.md")
	if err != nil {
		t.Fatal(err)
	}
	// Строки таблицы: | элемент | уровень | `флаг` | поведение |
	row := regexp.MustCompile("(?m)^\\|[^|]+\\|\\s*(L\\d)([^|]*)\\|\\s*`([a-z0-9_]+)`")
	seen := 0
	for _, m := range row.FindAllStringSubmatch(string(md), -1) {
		seen++
		name, qualified := m[3], strings.TrimSpace(m[2]) != ""
		fl, ok := f.Flags[name]
		if !ok {
			t.Errorf("флаг %s из матрицы 1.3 отсутствует в config/flags.yaml", name)
			continue
		}
		// «L1 в виде ручной подборки»: уровень относится к ручному варианту, флаг — к автоматическому.
		if !qualified && fl.Level != m[1] {
			t.Errorf("флаг %s: уровень в матрице %s, в flags.yaml %s", name, m[1], fl.Level)
		}
	}
	if seen == 0 {
		t.Fatal("в матрице 1.3 не найдено ни одного флага: формат таблицы изменился?")
	}

	// HTML главной с флагами из config/flags.yaml не содержит элементов старших уровней.
	rec := httptest.NewRecorder()
	server.New(server.Deps{Flags: f, Home: fixture{}}).ServeHTTP(rec, server.Adult(httptest.NewRequest(http.MethodGet, "/", nil)))
	body := rec.Body.String()
	for _, s := range []string{"/static/placeholders/cover-02.svg", "ТОП-1", "Орбита"} {
		if !strings.Contains(body, s) {
			t.Fatalf("фикстура не отрисована: нет %q (проверка флагов была бы пустой)", s)
		}
	}
	hidden := []string{"/top"}
	if !f.Enabled("articles") {
		hidden = append(hidden, "Статьи", "/articles")
	}
	if !f.Enabled("auth_ui") {
		hidden = append(hidden, "Войти", "/login")
	} else {
		// Кнопка ведёт на /account/login; ссылки на админский /login быть не должно.
		hidden = append(hidden, `href="/login"`)
	}
	if !f.Enabled("feedback") {
		hidden = append(hidden, "Обратная связь")
	}
	if !f.Enabled("ratings") {
		hidden = append(hidden, "Топ по оценкам", "★")
	}
	for _, s := range hidden {
		if strings.Contains(body, s) {
			t.Errorf("на главной виден элемент старшего уровня: %q", s)
		}
	}
	if f.Enabled("auth_ui") && !strings.Contains(body, `href="/account/login"`) {
		t.Error("при включённом auth_ui на главной нет кнопки «Войти»")
	}
	if f.Enabled("feedback") && !strings.Contains(body, `href="/feedback"`) {
		t.Error("при включённом feedback на главной нет ссылки «Обратная связь»")
	}
	if f.Enabled("articles") && !strings.Contains(body, `href="/articles"`) {
		t.Error("при включённом articles на главной нет пункта «Статьи»")
	}
}

// Любой список с пагинацией ограничивает размер и номер страницы сверху; per_page не принимается.
func TestPaginationUpperLimit(t *testing.T) {
	if catalog.PageSize > catalog.MaxPageSize {
		t.Fatalf("PageSize %d > MaxPageSize %d", catalog.PageSize, catalog.MaxPageSize)
	}
	for _, raw := range []string{"", "page=500", "per_page=100000", "limit=100000"} {
		v, _ := url.ParseQuery(raw)
		q, err := catalog.Parse(v)
		if err != nil {
			t.Fatalf("%q: %v", raw, err)
		}
		if q.Limit() > catalog.MaxPageSize {
			t.Fatalf("%q: limit %d", raw, q.Limit())
		}
	}
	for _, raw := range []string{"page=501", "page=99999999999999999999"} {
		v, _ := url.ParseQuery(raw)
		if _, err := catalog.Parse(v); err == nil {
			t.Fatalf("%q: ожидалась ошибка", raw)
		}
	}
	for _, p := range []string{"/catalog?page=501", "/search?q=a&page=501"} {
		rec := httptest.NewRecorder()
		server.New(server.Deps{}).ServeHTTP(rec, server.Adult(httptest.NewRequest(http.MethodGet, p, nil)))
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("%s: %d", p, rec.Code)
		}
	}
}

// checkException — исключение из правила уровней (docs/spec/rules.md, раздел 1): файл в репозитории,
// в нём риск, компенсирующие меры, ответственный, срок действия и план устранения; срок не истёк
// и совпадает с exception_until в config/flags.yaml.
func checkException(t *testing.T, name string, fl flags.Flag) {
	t.Helper()
	if !strings.HasPrefix(fl.Exception, "docs/adr/") || strings.Contains(fl.Exception, "..") {
		t.Errorf("флаг %s: исключение должно быть ADR в docs/adr/: %q", name, fl.Exception)
		return
	}
	b, err := os.ReadFile(root + fl.Exception)
	if err != nil {
		t.Errorf("флаг %s: файл исключения: %v", name, err)
		return
	}
	doc := string(b)
	for _, part := range []string{"**Риск.**", "**Компенсирующие меры.**", "**Ответственный.**", "**Срок действия.**", "**План устранения.**", "`" + name + "`", fl.ExceptionUntil} {
		if !strings.Contains(doc, part) {
			t.Errorf("флаг %s: в %s нет %q", name, fl.Exception, part)
		}
	}
	until, err := time.Parse(time.DateOnly, fl.ExceptionUntil)
	if err != nil {
		t.Errorf("флаг %s: exception_until: %v", name, err)
		return
	}
	if time.Now().After(until.Add(24 * time.Hour)) {
		t.Errorf("флаг %s: срок исключения истёк %s — продлите письменно или выключите флаг", name, fl.ExceptionUntil)
	}
}
