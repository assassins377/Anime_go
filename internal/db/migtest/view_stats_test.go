package migtest

import (
	"context"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	dbfiles "goanime/db"
	"goanime/internal/db"
	"goanime/internal/viewstats"
)

func TestViewStatsDailyWindow(t *testing.T) {
	url := tempDB(t)
	ctx := context.Background()
	p, _ := provider(t, asRole(t, url, migratorRole))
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

	var a, b int64
	if err := pool.QueryRow(ctx, `SELECT id FROM anime WHERE status='published' ORDER BY id LIMIT 1`).Scan(&a); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `SELECT id FROM anime WHERE status='published' ORDER BY id OFFSET 1 LIMIT 1`).Scan(&b); err != nil {
		t.Fatal(err)
	}
	add := func(id int64, daysAgo, views int) {
		t.Helper()
		if _, err := pool.Exec(ctx, `INSERT INTO anime_view_daily (anime_id, day, views)
			VALUES ($1, ((now() AT TIME ZONE 'UTC')::date - $2::int), $3)`, id, daysAgo, views); err != nil {
			t.Fatal(err)
		}
	}
	add(a, 0, 5)
	add(a, 6, 3)
	add(b, 0, 2)
	add(a, 40, 50) // вне 30, внутри 90
	add(a, 100, 7) // вне 90

	svc := viewstats.Service{Q: db.New(pool)}
	s7, err := svc.Site(ctx, 7)
	if err != nil {
		t.Fatal(err)
	}
	if len(s7.Points) != 7 || s7.Total != 10 { // 5+3+2
		t.Fatalf("сайт 7: n=%d total=%d", len(s7.Points), s7.Total)
	}
	s30, err := svc.Site(ctx, 30)
	if err != nil {
		t.Fatal(err)
	}
	if len(s30.Points) != 30 || s30.Total != 10 {
		t.Fatalf("сайт 30: n=%d total=%d (40-дневная не должна входить)", len(s30.Points), s30.Total)
	}
	s90, err := svc.Site(ctx, 90)
	if err != nil {
		t.Fatal(err)
	}
	if len(s90.Points) != 90 || s90.Total != 60 { // +50, без 100-дневной
		t.Fatalf("сайт 90: n=%d total=%d", len(s90.Points), s90.Total)
	}

	an, err := svc.Anime(ctx, a, 7)
	if err != nil {
		t.Fatal(err)
	}
	if an.Total != 8 || an.Points[len(an.Points)-1].Views != 5 {
		t.Fatalf("тайтл 7: %+v", an)
	}
	an90, err := svc.Anime(ctx, a, 90)
	if err != nil {
		t.Fatal(err)
	}
	if an90.Total != 58 {
		t.Fatalf("тайтл 90: %d", an90.Total)
	}

	// нулевой день в середине окна 7 есть
	mid := 0
	for i, p := range s7.Points {
		if i != 0 && i != 6 && p.Views == 0 {
			mid++
		}
	}
	if mid == 0 {
		t.Fatalf("ожидали нули в окне: %+v", s7.Points)
	}
}
