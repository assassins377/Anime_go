// Package migtest проверяет миграции goose вверх и вниз и seed на отдельной временной БД.
// Требует ADMIN_DATABASE_URL — суперпользователь (make db-up); без него тест пропускается,
// а в CI (CI=true или REQUIRE_DB=1) падает. Миграции применяются ролью goanime_migrator (ADR 0003).
package migtest

import (
	"context"
	"database/sql"
	"fmt"
	neturl "net/url"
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

const (
	migratorRole = "goanime_migrator"
	appRole      = "goanime_app"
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
	base := os.Getenv("ADMIN_DATABASE_URL")
	required := os.Getenv("CI") == "true" || os.Getenv("REQUIRE_DB") == "1"
	if base == "" {
		if required {
			t.Fatal("ADMIN_DATABASE_URL не задан, а CI=true или REQUIRE_DB=1: тесты БД обязательны")
		}
		t.Skip("ADMIN_DATABASE_URL не задан: запустите make db-up")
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
	// pgx.ConnConfig.ConnString() возвращает исходную строку, поэтому имя БД меняем в URL.
	u, err := neturl.Parse(base)
	if err != nil {
		t.Fatal(err)
	}
	u.Path = "/" + name
	dbURL := u.String()
	conn, err := pgx.Connect(ctx, dbURL)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(ctx)
	if _, err := conn.Exec(ctx, rolesSQL(t)); err != nil {
		t.Fatalf("scripts/db/roles.sql: %v", err)
	}
	var cur string
	if err := conn.QueryRow(ctx, `SELECT current_database()`).Scan(&cur); err != nil || cur != name {
		t.Fatalf("временная БД: %q %v", cur, err)
	}
	return dbURL
}

// rolesSQL — scripts/db/roles.sql, тот же файл, что на сервере и в docker initdb.
func rolesSQL(t *testing.T) string {
	t.Helper()
	b, err := os.ReadFile("../../../scripts/db/roles.sql")
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// asRole — тот же URL, но сессия работает под ролью role (SET ROLE при подключении):
// у суперпользователя после SET ROLE остаются только права этой роли.
func asRole(t *testing.T, url, role string) string {
	t.Helper()
	u, err := neturl.Parse(url)
	if err != nil {
		t.Fatal(err)
	}
	q := u.Query()
	q.Set("role", role) // неизвестный pgx параметр уходит в startup-пакет как GUC role
	u.RawQuery = q.Encode()
	return u.String()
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
	p, sqldb := provider(t, asRole(t, tempDB(t), migratorRole))
	ctx := context.Background()
	if _, err := p.Up(ctx); err != nil {
		t.Fatalf("up: %v", err)
	}
	if n := tables(t, sqldb); n != 36 { // 00029: episode_comments, comment_reports, viewer_sanctions, sanction_appeals; 00030 не добавляет таблиц
		t.Fatalf("после up ожидалось 36 таблиц, есть %d", n)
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
	p, _ := provider(t, asRole(t, url, migratorRole))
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
	if len(list) != 30 {
		t.Fatalf("опубликованных тайтлов %d, ожидалось 30", len(list))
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
	svc := catalog.Service{Q: db.New(pool)}
	all, err := svc.List(ctx, catalog.Query{Sort: "new", Page: 1})
	if err != nil {
		t.Fatal(err)
	}
	if all.Total != 30 || len(all.Cards) != 24 {
		t.Fatalf("total %d cards %d", all.Total, len(all.Cards))
	}
	for _, q := range []catalog.Query{
		{Sort: "new", Page: 1}, {Sort: "title", Page: 1}, {Sort: "year", Page: 1}, {Sort: "rating", Page: 1},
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
	if len(p2.Cards) != 6 {
		t.Fatalf("на второй странице ожидалось 6, получено %d", len(p2.Cards))
	}
	ann, _ := svc.List(ctx, catalog.Query{Status: "announced", Sort: "new", Page: 1})
	if ann.Total != 1 || ann.Cards[0].Slug != "frieren-season-3" || ann.Cards[0].StatusLabel != "Анонсировано" {
		t.Fatalf("фильтр status=announced: %+v", ann)
	}
	done, _ := svc.List(ctx, catalog.Query{Status: "completed", Kind: "movie", Sort: "new", Page: 1})
	if done.Total != 5 {
		t.Fatalf("status=completed&kind=movie: %d", done.Total)
	}
	for _, st := range []string{"ongoing", "paused", "cancelled"} {
		if l, _ := svc.List(ctx, catalog.Query{Status: st, Sort: "new", Page: 1}); l.Total != 0 {
			t.Fatalf("status=%s: %d", st, l.Total)
		}
	}
}

func TestPagesServiceOnSeed(t *testing.T) {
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
	// Соседи: у первого нет «назад», у последнего опубликованного нет «вперёд», в середине — оба.
	eps := a.Episodes
	first, err := svc.Episode(ctx, "fullmetal-alchemist-brotherhood", eps[0].Number)
	if err != nil || first.AnimeTitle != a.Title || first.Number != eps[0].Number || first.Prev != "" {
		t.Fatalf("первый эпизод: %+v %v", first, err)
	}
	if len(eps) > 1 && first.Next != eps[1].URL {
		t.Fatalf("первый эпизод: next %q, want %q", first.Next, eps[1].URL)
	}
	lastEp, err := svc.Episode(ctx, "fullmetal-alchemist-brotherhood", eps[len(eps)-1].Number)
	if err != nil || lastEp.Next != "" || (len(eps) > 1 && lastEp.Prev != eps[len(eps)-2].URL) {
		t.Fatalf("последний эпизод: %+v %v", lastEp, err)
	}
	if len(eps) > 2 {
		mid, err := svc.Episode(ctx, "fullmetal-alchemist-brotherhood", eps[1].Number)
		if err != nil || mid.Prev != eps[0].URL || mid.Next != eps[2].URL {
			t.Fatalf("средний эпизод: %+v %v", mid, err)
		}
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

func TestReleaseStatusAndRelations(t *testing.T) {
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
	id := func(slug string) (n int64) {
		if err := pool.QueryRow(ctx, `SELECT id FROM anime WHERE slug = $1`, slug).Scan(&n); err != nil {
			t.Fatal(slug, err)
		}
		return n
	}
	fr, fr2 := id("frieren"), id("frieren-season-2")
	// Значение по умолчанию и проверка enum.
	var st string
	if err := pool.QueryRow(ctx, `INSERT INTO anime (slug, title, kind, year) VALUES ('rs-default', 'x', 'tv', 2020) RETURNING release_status`).Scan(&st); err != nil || st != "completed" {
		t.Fatalf("default release_status: %q %v", st, err)
	}
	if _, err := pool.Exec(ctx, `UPDATE anime SET release_status = 'finished' WHERE slug = 'rs-default'`); err == nil {
		t.Fatal("недопустимый release_status принят")
	}
	if _, err := pool.Exec(ctx, `UPDATE anime SET release_status = NULL WHERE slug = 'rs-default'`); err == nil {
		t.Fatal("NULL release_status принят")
	}
	// Ограничения связей.
	for name, q := range map[string]string{
		"самосвязь":       fmt.Sprintf(`INSERT INTO anime_relations VALUES (%d, %d, 'other')`, fr, fr),
		"дубль пары":      fmt.Sprintf(`INSERT INTO anime_relations VALUES (%d, %d, 'spin_off')`, fr, fr2),
		"неизвестный вид": fmt.Sprintf(`INSERT INTO anime_relations VALUES (%d, %d, 'remake')`, fr2, id("cowboy-bebop")),
		"нет тайтла":      fmt.Sprintf(`INSERT INTO anime_relations VALUES (%d, 999999, 'other')`, fr),
	} {
		if _, err := pool.Exec(ctx, q); err == nil {
			t.Errorf("%s: вставка должна падать", name)
		}
	}
	q := db.New(pool)
	rel, err := q.ListRelatedAnime(ctx, fr)
	if err != nil {
		t.Fatal(err)
	}
	if len(rel) != 1 || rel[0].Slug != "frieren-season-2" || rel[0].Relation != db.RelationKindSequel {
		t.Fatalf("frieren: только опубликованный сиквел, без черновика: %+v", rel)
	}
	// Снятие с публикации скрывает связь.
	if _, err := pool.Exec(ctx, `UPDATE anime SET status = 'draft', published_at = NULL WHERE id = $1`, fr2); err != nil {
		t.Fatal(err)
	}
	if rel, _ = q.ListRelatedAnime(ctx, fr); len(rel) != 0 {
		t.Fatalf("черновик в связанных: %+v", rel)
	}
	// Удаление тайтла удаляет связи (ON DELETE CASCADE).
	if _, err := pool.Exec(ctx, `DELETE FROM anime WHERE id = $1`, fr2); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM anime_relations WHERE anime_id = $1 OR related_id = $1`, fr2).Scan(&n); err != nil || n != 0 {
		t.Fatalf("связи удалённого тайтла: %d %v", n, err)
	}
	// Страница тайтла через сервис: статус и связанное.
	svc := catalog.Service{Q: q}
	a, err := svc.Anime(ctx, "jujutsu-kaisen")
	if err != nil || a.StatusLabel != "Вышел" || len(a.Related) != 1 || a.Related[0].Badge != "Приквел" || a.Related[0].Slug != "jujutsu-kaisen-0" {
		t.Fatalf("jujutsu-kaisen: %+v %v", a.Related, err)
	}
	if b, _ := svc.Anime(ctx, "cowboy-bebop"); len(b.Related) != 0 {
		t.Fatalf("у Ковбоя Бибопа связей нет: %+v", b.Related)
	}
}
