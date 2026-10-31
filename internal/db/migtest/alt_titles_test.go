package migtest

import (
	"context"
	"strings"
	"testing"

	"goanime/internal/catalog"
	"goanime/internal/db"
)

// Поиск находит тайтл по «Другим названиям»: подстрока — в любом из них, короткий запрос — начало любого.
func TestSearchAltTitles(t *testing.T) {
	ctx := context.Background()
	svc := catalog.Service{Q: db.New(seededPool(t))}
	slugs := func(q string) string {
		l, err := svc.List(ctx, catalog.Query{Q: q, Sort: "title", Page: 1})
		if err != nil {
			t.Fatal(err)
		}
		var s []string
		for _, c := range l.Cards {
			s = append(s, c.Slug)
		}
		return strings.Join(s, ",")
	}
	for q, want := range map[string]string{
		"frieren":      "frieren,frieren-season-2,frieren-season-3", // «Провожающая…» по-русски, Frieren — только в других названиях
		"Spy x Family": "spy-x-family",
		"Demon Slayer": "demon-slayer,demon-slayer-mugen-train",
		"Sp":           "spy-x-family,spirited-away", // начало первой строки (Spy x Family) и второй (Spirited Away); порядок — по русскому названию
		"ir":           "",                           // короткий запрос — только начало названия, не середина («Spirited», «Frieren»)
		"Steins;Gate":  "steins-gate",
	} {
		if got := slugs(q); got != want {
			t.Errorf("q=%q: %s, ждали %s", q, got, want)
		}
	}
	// Страница тайтла отдаёт названия по порядку.
	a, err := svc.Anime(ctx, "frieren")
	if err != nil || strings.Join(a.AltTitles, "|") != "Sousou no Frieren|Frieren: Beyond Journey's End" || strings.HasPrefix(a.Synopsis, "Sousou") {
		t.Fatalf("тайтл: %q %q %v", a.AltTitles, a.Synopsis, err)
	}
}

// Миграция 00012 переносит латинский префикс описания в «Другие названия»; кириллица и короткие префиксы не трогаются.
// Down возвращает первое название в описание.
func TestMigrationAltTitlesBackfill(t *testing.T) {
	ctx := context.Background()
	p, sqldb := provider(t, asRole(t, tempDB(t), migratorRole))
	if _, err := p.UpTo(ctx, 11); err != nil {
		t.Fatal(err)
	}
	if _, err := sqldb.ExecContext(ctx, `INSERT INTO anime (slug, title, synopsis, kind, year) VALUES
		('a', 'А', 'Sousou no Frieren. Эльфийка-маг.', 'tv', 2023),
		('b', 'Б', 'Русское начало. Текст.', 'tv', 2023),
		('c', 'В', 'Dr. Stone — учёный.', 'tv', 2019),
		('d', 'Г', 'Steins;Gate. Машина.
Вторая строка.', 'tv', 2011)`); err != nil {
		t.Fatal(err)
	}
	if _, err := p.UpTo(ctx, 12); err != nil {
		t.Fatal(err)
	}
	want := map[string][2]string{
		"a": {"Sousou no Frieren", "Эльфийка-маг."},
		"b": {"", "Русское начало. Текст."},
		"c": {"", "Dr. Stone — учёный."},
		"d": {"Steins;Gate", "Машина.\nВторая строка."},
	}
	check := func(stage string, alt bool) {
		for slug, w := range want {
			var at, syn string
			q := `SELECT '', synopsis FROM anime WHERE slug = $1`
			if alt {
				q = `SELECT alt_titles, synopsis FROM anime WHERE slug = $1`
			}
			if err := sqldb.QueryRowContext(ctx, q, slug).Scan(&at, &syn); err != nil {
				t.Fatal(err)
			}
			if alt && (at != w[0] || syn != w[1]) {
				t.Errorf("%s %s: alt=%q synopsis=%q", stage, slug, at, syn)
			}
			if !alt && w[0] != "" && syn != w[0]+". "+w[1] {
				t.Errorf("%s %s: synopsis=%q", stage, slug, syn)
			}
		}
	}
	check("up", true)
	if _, err := p.DownTo(ctx, 11); err != nil {
		t.Fatal(err)
	}
	check("down", false)
}
