package migtest

import (
	"context"
	"slices"
	"testing"

	"goanime/internal/catalog"
	"goanime/internal/db"
	"goanime/internal/i18n"
	"goanime/web/view"
)

func listingSlugs(t *testing.T, svc catalog.Service, q catalog.Query) []string {
	t.Helper()
	if q.Sort == "" {
		q.Sort = "title"
	}
	if q.Page == 0 {
		q.Page = 1
	}
	l, err := svc.List(context.Background(), q)
	if err != nil {
		t.Fatal(err)
	}
	out := make([]string, 0, len(l.Cards))
	for _, c := range l.Cards {
		out = append(out, c.Slug)
	}
	return out
}

func hasSlug(slugs []string, s string) bool { return slices.Contains(slugs, s) }

func TestCatalogFilterQueries(t *testing.T) {
	svc := catalog.Service{Q: db.New(seededPool(t))}

	orGenres := listingSlugs(t, svc, catalog.Query{Genres: []string{"sports", "comedy"}})
	if !hasSlug(orGenres, "haikyuu") || !hasSlug(orGenres, "one-punch-man") || !hasSlug(orGenres, "kaguya-sama") {
		t.Fatalf("OR жанров: %v", orGenres)
	}
	if hasSlug(orGenres, "death-note") || hasSlug(orGenres, "frieren") {
		t.Fatalf("лишние в OR жанров: %v", orGenres)
	}

	// action OR, но не drama: one-punch-man есть, attack-on-titan (action+drama) нет.
	excl := listingSlugs(t, svc, catalog.Query{Genres: []string{"action"}, Exclude: []string{"drama"}})
	if !hasSlug(excl, "one-punch-man") || !hasSlug(excl, "demon-slayer") {
		t.Fatalf("exclude: нет ожидаемых %v", excl)
	}
	if hasSlug(excl, "attack-on-titan") || hasSlug(excl, "fullmetal-alchemist-brotherhood") || hasSlug(excl, "cowboy-bebop") {
		t.Fatalf("exclude пропустил drama: %v", excl)
	}

	studios := listingSlugs(t, svc, catalog.Query{Studios: []string{"madhouse", "studio-ghibli"}})
	if !hasSlug(studios, "death-note") || !hasSlug(studios, "spirited-away") || !hasSlug(studios, "frieren") {
		t.Fatalf("студии OR: %v", studios)
	}
	if hasSlug(studios, "attack-on-titan") {
		t.Fatalf("чужая студия: %v", studios)
	}

	years := listingSlugs(t, svc, catalog.Query{YearFrom: 2020, YearTo: 2022})
	for _, s := range []string{"jujutsu-kaisen", "jujutsu-kaisen-0", "spy-x-family", "cyberpunk-edgerunners", "demon-slayer-mugen-train"} {
		if !hasSlug(years, s) {
			t.Errorf("диапазон 2020–2022: нет %s в %v", s, years)
		}
	}
	if hasSlug(years, "frieren") || hasSlug(years, "kaguya-sama") {
		t.Fatalf("год вне диапазона: %v", years)
	}

	onlyFrom := listingSlugs(t, svc, catalog.Query{YearFrom: 2026})
	if !hasSlug(onlyFrom, "frieren-season-2") || !hasSlug(onlyFrom, "frieren-season-3") || hasSlug(onlyFrom, "frieren") {
		t.Fatalf("year_from=2026: %v", onlyFrom)
	}

	movies := listingSlugs(t, svc, catalog.Query{Kind: "movie"})
	for _, s := range []string{"spirited-away", "your-name", "a-silent-voice", "demon-slayer-mugen-train", "jujutsu-kaisen-0"} {
		if !hasSlug(movies, s) {
			t.Errorf("kind=movie: нет %s", s)
		}
	}
	if hasSlug(movies, "frieren") || hasSlug(movies, "hellsing-ultimate") {
		t.Fatalf("не movie в фильмах: %v", movies)
	}

	announced := listingSlugs(t, svc, catalog.Query{Status: "announced"})
	if len(announced) != 1 || announced[0] != "frieren-season-3" {
		t.Fatalf("status=announced: %v", announced)
	}
	completed := listingSlugs(t, svc, catalog.Query{Status: "completed", Kind: "ova"})
	if !hasSlug(completed, "hellsing-ultimate") || hasSlug(completed, "draft-unreleased-two") {
		t.Fatalf("status+kind: %v", completed)
	}

	// Комбинация категорий — AND: comedy AND madhouse → one-punch-man, не kaguya (A-1).
	and := listingSlugs(t, svc, catalog.Query{Genres: []string{"comedy"}, Studios: []string{"madhouse"}})
	if !hasSlug(and, "one-punch-man") || hasSlug(and, "kaguya-sama") || hasSlug(and, "haikyuu") {
		t.Fatalf("AND категорий: %v", and)
	}

	// Черновики не видны даже по жанру/студии/году.
	hidden := listingSlugs(t, svc, catalog.Query{Genres: []string{"drama"}, YearFrom: 2026})
	if hasSlug(hidden, "draft-unreleased-one") || hasSlug(hidden, "draft-unreleased-two") {
		t.Fatalf("черновик в каталоге: %v", hidden)
	}
}

func TestCatalogListsPublishedWithoutStreamRights(t *testing.T) {
	ctx := context.Background()
	pool := seededPool(t)
	svc := catalog.Service{Q: db.New(pool)}

	// У seed нет строк content_rights: опубликованный тайтл без прав на показ всё равно в каталоге.
	all := listingSlugs(t, svc, catalog.Query{})
	if !hasSlug(all, "frieren") || hasSlug(all, "draft-unreleased-one") {
		t.Fatalf("без прав: %v", all)
	}

	var id int64
	if err := pool.QueryRow(ctx, `SELECT id FROM anime WHERE slug = 'frieren'`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO content_rights (anime_id, basis, holder, contract_ref, territories, uses, valid_from, state)
		VALUES ($1, 'licensed', 'Test Holder', 'TEST-1', 'JP', 'stream', current_date, 'revoked')`, id); err != nil {
		t.Fatal(err)
	}
	after := listingSlugs(t, svc, catalog.Query{Genres: []string{"fantasy"}, Studios: []string{"madhouse"}, Status: "completed"})
	if !hasSlug(after, "frieren") {
		t.Fatal("отозванные территориальные права не должны скрывать опубликованный тайтл из каталога")
	}
	if hasSlug(after, "draft-unreleased-one") {
		t.Fatal("черновик не должен появиться")
	}
}

func TestCatalogFacetLabelsUseNameEn(t *testing.T) {
	ctx := context.Background()
	pool := seededPool(t)
	if _, err := pool.Exec(ctx, `UPDATE genres SET name_en = 'Action EN' WHERE slug = 'action';
		UPDATE studios SET name_en = 'Madhouse EN' WHERE slug = 'madhouse'`); err != nil {
		t.Fatal(err)
	}
	svc := catalog.Service{Q: db.New(pool)}
	labelOf := func(opts []view.Option, slug string) string {
		for _, o := range opts {
			if o.Value == slug {
				return o.Label
			}
		}
		return ""
	}
	l, err := svc.List(ctx, catalog.Query{Sort: "title", Page: 1})
	if err != nil {
		t.Fatal(err)
	}
	if got := labelOf(l.GenreOptions, "action"); got != "Экшен" {
		t.Fatalf("без контекста EN: жанр %q", got)
	}
	if got := labelOf(l.StudioOptions, "madhouse"); got != "Madhouse" {
		t.Fatalf("без контекста EN: студия %q", got)
	}
	if len(l.StudioOptions) == 0 || len(l.ExcludeOptions) != len(l.GenreOptions) {
		t.Fatalf("фасеты: studios=%d exclude=%d genres=%d", len(l.StudioOptions), len(l.ExcludeOptions), len(l.GenreOptions))
	}
	en := i18n.WithContent(i18n.With(ctx, i18n.EN, "/"), true)
	enList, err := svc.List(en, catalog.Query{Sort: "title", Page: 1})
	if err != nil {
		t.Fatal(err)
	}
	if got := labelOf(enList.GenreOptions, "action"); got != "Action EN" {
		t.Fatalf("EN+флаг: жанр %q", got)
	}
	if got := labelOf(enList.StudioOptions, "madhouse"); got != "Madhouse EN" {
		t.Fatalf("EN+флаг: студия %q", got)
	}
	if got := labelOf(enList.ExcludeOptions, "action"); got != "Action EN" {
		t.Fatalf("EN exclude: %q", got)
	}
}
