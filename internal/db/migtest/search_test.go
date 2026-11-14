package migtest

import (
	"context"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	dbfiles "goanime/db"
	"goanime/internal/catalog"
	"goanime/internal/db"
)

func seededPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	ctx := context.Background()
	url := tempDB(t)
	p, _ := provider(t, asRole(t, url, migratorRole))
	if _, err := p.Up(ctx); err != nil {
		t.Fatal(err)
	}
	pool, err := pgxpool.New(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if _, err := pool.Exec(ctx, dbfiles.Seed); err != nil {
		t.Fatal(err)
	}
	return pool
}

// Короткий запрос (< catalog.MinSubstringLen) ищет только начало названия.
func TestShortSearchIsPrefix(t *testing.T) {
	ctx := context.Background()
	svc := catalog.Service{Q: db.New(seededPool(t))}
	slugs := func(q string) []string {
		l, err := svc.List(ctx, catalog.Query{Q: q, Sort: "title", Page: 1})
		if err != nil {
			t.Fatal(err)
		}
		var s []string
		for _, c := range l.Cards {
			s = append(s, c.Slug)
		}
		return s
	}
	// «во» как подстрока есть в «Провожающая…» и «Твоё имя», но короткий запрос — только префикс.
	if got := slugs("во"); strings.Join(got, ",") != "haikyuu" {
		t.Fatalf("q=во: %v", got)
	}
	if got := slugs("Мо"); strings.Join(got, ",") != "mob-psycho-100,mob-psycho-100-ii" {
		t.Fatalf("q=Мо: %v", got)
	}
	// С трёх символов — подстрока.
	if got := slugs("вож"); len(got) != 3 {
		t.Fatalf("q=вож (Провожающая ×3): %v", got)
	}
	if got := slugs("%"); len(got) != 0 {
		t.Fatalf("q=%%: %v", got)
	}
}

// Планы: поиск может идти по GIN pg_trgm и для подстроки, и для короткого префикса.
// На 30 строках планировщик предпочёл бы seq scan, поэтому в транзакции, которая откатывается,
// снимаются B-tree индексы anime_pub_* и seq scan.
func TestSearchPlansUseTrigramIndex(t *testing.T) {
	ctx := context.Background()
	pool := seededPool(t)
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	rows, err := tx.Query(ctx, `SELECT indexname FROM pg_indexes WHERE tablename = 'anime' AND indexname LIKE 'anime_pub_%'
		AND indexname NOT IN ('anime_pub_title_trgm_idx', 'anime_pub_alt_titles_trgm_idx')`)
	if err != nil {
		t.Fatal(err)
	}
	var idx []string
	for rows.Next() {
		var n string
		_ = rows.Scan(&n)
		idx = append(idx, n)
	}
	rows.Close()
	for _, n := range idx {
		if _, err := tx.Exec(ctx, `DROP INDEX `+n); err != nil { // имена из pg_indexes, не из ввода
			t.Fatal(err)
		}
	}
	if _, err := tx.Exec(ctx, `SET LOCAL enable_seqscan = off`); err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{"во", "абв", "Провожающая", "100"} {
		var plan []string
		// Индексы названия и «Других названий» (00012). title_en (00030) проверяется отдельно:
		// при пустых title_en планировщик может не открывать anime_pub_title_en_trgm_idx.
		r, err := tx.Query(ctx, `EXPLAIN (COSTS OFF) SELECT count(*) FROM anime a WHERE a.status = 'published'
			AND (a.title ILIKE $1 OR (E'\n' || a.alt_titles) ILIKE $2)`, catalog.SearchPattern(q), catalog.AltSearchPattern(q))
		if err != nil {
			t.Fatal(err)
		}
		for r.Next() {
			var l string
			_ = r.Scan(&l)
			plan = append(plan, l)
		}
		r.Close()
		p := strings.Join(plan, "\n")
		if !strings.Contains(p, "anime_pub_title_trgm_idx") || !strings.Contains(p, "anime_pub_alt_titles_trgm_idx") {
			t.Errorf("q=%q (%s): план без GIN-индекса:\n%s", q, catalog.SearchPattern(q), p)
		}
		t.Logf("q=%q pattern=%q\n%s", q, catalog.SearchPattern(q), p)
	}
}

// Поиск находит тайтл по необязательному английскому названию (00030).
func TestSearchFindsTitleEn(t *testing.T) {
	ctx := context.Background()
	pool := seededPool(t)
	tag, err := pool.Exec(ctx, `UPDATE anime SET title_en = 'Moonlit Harbor' WHERE id = (SELECT id FROM anime WHERE status = 'published' ORDER BY id LIMIT 1)`)
	if err != nil {
		t.Fatal(err)
	}
	if tag.RowsAffected() != 1 {
		t.Fatal("нет опубликованного тайтла для title_en")
	}
	svc := catalog.Service{Q: db.New(pool)}
	l, err := svc.List(ctx, catalog.Query{Q: "Moonlit", Sort: "title", Page: 1})
	if err != nil {
		t.Fatal(err)
	}
	if l.Total == 0 || len(l.Cards) == 0 {
		t.Fatalf("поиск по title_en пуст: total=%d cards=%d", l.Total, len(l.Cards))
	}
}
