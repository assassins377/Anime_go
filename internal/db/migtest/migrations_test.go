// Package migtest проверяет миграции goose вверх и вниз и seed на отдельной временной БД.
// Требует DATABASE_URL (make db-up); без него тест пропускается.
package migtest

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"

	dbfiles "goanime/db"
	"goanime/internal/catalog"
	"goanime/internal/db"
	"goanime/internal/migrate"
)

func provider(t *testing.T, url string) (*goose.Provider, *sql.DB) {
	t.Helper()
	sqldb, err := sql.Open("pgx", url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = sqldb.Close() })
	p, err := migrate.NewProvider(sqldb)
	if err != nil {
		t.Fatal(err)
	}
	return p, sqldb
}

// tempDB создаёт пустую БД и возвращает её URL; удаляет её по завершении теста.
func tempDB(t *testing.T) string {
	t.Helper()
	base := os.Getenv("DATABASE_URL")
	required := os.Getenv("CI") == "true" || os.Getenv("REQUIRE_DB") == "1"
	if base == "" {
		if required {
			t.Fatal("DATABASE_URL не задан, а CI=true или REQUIRE_DB=1: тесты БД обязательны")
		}
		t.Skip("DATABASE_URL не задан: запустите make db-up")
	}
	ctx := context.Background()
	admin, err := pgx.Connect(ctx, base)
	if err != nil {
		if required {
			t.Fatalf("БД недоступна: %v", err)
		}
		t.Skipf("БД недоступна: %v", err)
	}
	name := fmt.Sprintf("goanime_migtest_%d", time.Now().UnixNano())
	if _, err := admin.Exec(ctx, "CREATE DATABASE "+pgx.Identifier{name}.Sanitize()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = admin.Exec(ctx, "DROP DATABASE IF EXISTS "+pgx.Identifier{name}.Sanitize()+" WITH (FORCE)")
		admin.Close(ctx)
	})
	cfg, err := pgx.ParseConfig(base)
	if err != nil {
		t.Fatal(err)
	}
	cfg.Database = name
	return cfg.ConnString()
}

func tables(t *testing.T, db *sql.DB) int {
	t.Helper()
	var n int
	if err := db.QueryRow(`SELECT count(*) FROM pg_tables WHERE schemaname = 'public' AND tablename <> 'goose_db_version'`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestMigrationsUpDownUp(t *testing.T) {
	p, sqldb := provider(t, tempDB(t))
	ctx := context.Background()
	if _, err := p.Up(ctx); err != nil {
		t.Fatalf("up: %v", err)
	}
	if n := tables(t, sqldb); n != 6 {
		t.Fatalf("после up ожидалось 6 таблиц, есть %d", n)
	}
	if _, err := p.DownTo(ctx, 0); err != nil {
		t.Fatalf("down: %v", err)
	}
	if n := tables(t, sqldb); n != 0 {
		t.Fatalf("после down остались таблицы: %d", n)
	}
	if _, err := p.Up(ctx); err != nil { // повторное применение после отката
		t.Fatalf("up again: %v", err)
	}
}

func TestSeedAndPublishedOnly(t *testing.T) {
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
	for i := 0; i < 2; i++ { // seed идемпотентен
		if _, err := pool.Exec(ctx, dbfiles.Seed); err != nil {
			t.Fatalf("seed #%d: %v", i+1, err)
		}
	}
	q := db.New(pool)
	list, err := q.ListLatestAnime(ctx, db.ListLatestAnimeParams{Limit: 100, Offset: 0})
	if err != nil {
		t.Fatal(err)
	}
	if len(list) < 20 || len(list) > 30 {
		t.Fatalf("опубликованных тайтлов %d, ожидалось 20–30", len(list))
	}
	for _, a := range list {
		if strings.HasPrefix(a.Slug, "draft-") {
			t.Fatalf("черновик %s попал в публичный список", a.Slug)
		}
	}
	if _, err := q.GetPublishedAnimeBySlug(ctx, "draft-unreleased-one"); err != pgx.ErrNoRows {
		t.Fatalf("черновик должен давать ErrNoRows, получено %v", err)
	}
	// Ограничение: published без published_at отвергается.
	if _, err := pool.Exec(ctx, `INSERT INTO anime (slug,title,kind,year,status) VALUES ('bad','x','tv',2020,'published')`); err == nil {
		t.Fatal("CHECK anime_published_at_chk не сработал")
	}
	// Удаление жанра, на который ссылаются, запрещено (RESTRICT).
	if _, err := pool.Exec(ctx, `DELETE FROM genres WHERE id = (SELECT genre_id FROM anime_genres LIMIT 1)`); err == nil {
		t.Fatal("ON DELETE RESTRICT для жанров не сработал")
	}
}

func TestCatalogServiceOnSeed(t *testing.T) {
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
	svc := catalog.Service{Q: db.New(pool)}
	all, err := svc.List(ctx, catalog.Query{Sort: "new", Page: 1})
	if err != nil {
		t.Fatal(err)
	}
	if all.Total != 24 || len(all.Cards) != 24 {
		t.Fatalf("total %d cards %d", all.Total, len(all.Cards))
	}
	for _, q := range []catalog.Query{
		{Sort: "new", Page: 1}, {Sort: "title", Page: 1}, {Sort: "year", Page: 1},
		{Q: "Черновик", Sort: "new", Page: 1}, {Q: "draft", Sort: "new", Page: 1},
	} {
		l, err := svc.List(ctx, q)
		if err != nil {
			t.Fatal(err)
		}
		for _, c := range l.Cards {
			if strings.HasPrefix(c.Slug, "draft-") {
				t.Fatalf("%+v: черновик %s в выдаче", q, c.Slug)
			}
		}
	}
	byYear, _ := svc.List(ctx, catalog.Query{Sort: "year", Page: 1})
	for i := 1; i < len(byYear.Cards); i++ {
		if byYear.Cards[i].Year > byYear.Cards[i-1].Year {
			t.Fatal("sort=year не по убыванию")
		}
	}
	s, _ := svc.List(ctx, catalog.Query{Q: "стальной", Sort: "new", Page: 1})
	if s.Total != 1 || s.Cards[0].Slug != "fullmetal-alchemist-brotherhood" {
		t.Fatalf("поиск без учёта регистра: %+v", s)
	}
	pct, _ := svc.List(ctx, catalog.Query{Q: "%", Sort: "new", Page: 1})
	if pct.Total != 0 {
		t.Fatalf("%% должен экранироваться, найдено %d", pct.Total)
	}
	ova, _ := svc.List(ctx, catalog.Query{Kind: "ova", Year: 2006, Sort: "new", Page: 1})
	if ova.Total != 1 || ova.Cards[0].Slug != "hellsing-ultimate" {
		t.Fatalf("фильтр kind+year: %+v", ova)
	}
	g, _ := svc.List(ctx, catalog.Query{Genre: "no-such-genre", Sort: "new", Page: 1})
	if g.Total != 0 {
		t.Fatal("несуществующий жанр должен давать пустой список")
	}
	p2, _ := svc.List(ctx, catalog.Query{Sort: "new", Page: 2})
	if len(p2.Cards) != 0 {
		t.Fatal("на seed всего одна страница")
	}
}

func TestPagesServiceOnSeed(t *testing.T) {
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
	svc := catalog.Service{Q: db.New(pool)}
	a, err := svc.Anime(ctx, "fullmetal-alchemist-brotherhood")
	if err != nil || len(a.Episodes) == 0 || len(a.Genres) == 0 || len(a.Studios) == 0 {
		t.Fatalf("%+v %v", a, err)
	}
	if _, err := svc.Anime(ctx, "draft-unreleased-one"); err != catalog.ErrNotFound {
		t.Fatalf("черновик: %v", err)
	}
	if _, err := svc.Anime(ctx, "no-such"); err != catalog.ErrNotFound {
		t.Fatalf("нет тайтла: %v", err)
	}
	if _, err := svc.Episode(ctx, "fullmetal-alchemist-brotherhood", a.Episodes[0].Number); err != nil {
		t.Fatal(err)
	}
	// Последний эпизод у части тайтлов — черновик (seed): номер за последним опубликованным → 404.
	last := a.Episodes[len(a.Episodes)-1].Number
	if _, err := svc.Episode(ctx, "fullmetal-alchemist-brotherhood", last+1); err != catalog.ErrNotFound {
		t.Fatalf("черновой эпизод: %v", err)
	}
	if _, err := svc.Episode(ctx, "draft-unreleased-one", 1); err != catalog.ErrNotFound {
		t.Fatalf("эпизод черновика тайтла: %v", err)
	}
	if n, err := svc.GenreName(ctx, "drama"); err != nil || n != "Драма" {
		t.Fatalf("%q %v", n, err)
	}
	if _, err := svc.GenreName(ctx, "nope"); err != catalog.ErrNotFound {
		t.Fatal(err)
	}
}
