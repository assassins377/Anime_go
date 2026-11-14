package migtest

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	dbfiles "goanime/db"
	"goanime/internal/catalog"
	"goanime/internal/db"
	"goanime/internal/rating"
	"goanime/web/view"
)

type sortTitle struct {
	id        int64
	slug      string
	kind      string
	published time.Time
}

func TestCatalogSortByRating(t *testing.T) {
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

	rows, err := pool.Query(ctx, `SELECT id, slug, kind, published_at FROM anime WHERE status = 'published' ORDER BY id`)
	if err != nil {
		t.Fatal(err)
	}
	var titles []sortTitle
	for rows.Next() {
		var x sortTitle
		if err := rows.Scan(&x.id, &x.slug, &x.kind, &x.published); err != nil {
			t.Fatal(err)
		}
		titles = append(titles, x)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	if len(titles) < 8 {
		t.Fatalf("нужно не меньше 8 опубликованных тайтлов, есть %d", len(titles))
	}
	a, c, e, d, b, g, z, h := titles[0], titles[1], titles[2], titles[3], titles[4], titles[5], titles[6], titles[7]

	hash := "$argon2id$v=19$m=65536,t=1,p=1$c2FsdHNhbHRzYWx0$aGFzaGhhc2hoYXNoaGFzaGhhc2hoYXNoaGFzaGhhc2g"
	nextUser := 0
	addVotes := func(aid int64, n, score int, disabled bool) {
		t.Helper()
		for range n {
			nextUser++
			var id int64
			if err := pool.QueryRow(ctx, `INSERT INTO viewer_users (email, password_hash, email_confirmed_at, disabled)
				VALUES ($1, $2, now(), $3) RETURNING id`, fmt.Sprintf("rsort%d@example.com", nextUser), hash, disabled).Scan(&id); err != nil {
				t.Fatal(err)
			}
			if _, err := pool.Exec(ctx, `INSERT INTO anime_ratings (user_id, anime_id, score) VALUES ($1, $2, $3)`, id, aid, score); err != nil {
				t.Fatal(err)
			}
		}
	}
	// Квалифицированные (порог = rating.MinShown = 3): C и H — 3×5.0 (ничья: published_at DESC, id DESC);
	// A — 50×4.8; E — 10×4.8; D — 3×4.0.
	// Ниже порога: B — 1×5.0; G — 2×5.0; Z — 5×5.0 только от отключённых (голоса не считаются).
	addVotes(a.id, 40, 5, false)
	addVotes(a.id, 10, 4, false)
	addVotes(c.id, 3, 5, false)
	addVotes(h.id, 3, 5, false)
	addVotes(e.id, 8, 5, false)
	addVotes(e.id, 2, 4, false)
	addVotes(d.id, 3, 4, false)
	addVotes(b.id, 1, 5, false)
	addVotes(g.id, 2, 5, false)
	addVotes(z.id, 5, 5, true)

	if rating.MinShown != 3 {
		t.Fatalf("тест построен на пороге показа средней 3, сейчас %d", rating.MinShown)
	}

	svc := catalog.Service{Q: db.New(pool), Ratings: true}
	cards := allCatalogCards(t, svc, catalog.Query{Sort: catalog.SortRating})
	if len(cards) != 30 {
		t.Fatalf("ожидали все 30 опубликованных, получили %d", len(cards))
	}
	got := slugList(cards)
	pos := func(s string) int {
		t.Helper()
		i := slices.Index(got, s)
		if i < 0 {
			t.Fatalf("%s нет в выдаче", s)
		}
		return i
	}

	// Ничья 5.0 / 3 голоса: как у остальных сортировок каталога — published_at DESC, id DESC.
	first, second := c, h
	if h.published.After(c.published) || (h.published.Equal(c.published) && h.id > c.id) {
		first, second = h, c
	}
	if pos(first.slug) != 0 || pos(second.slug) != 1 {
		t.Fatalf("ничья 5.0/3: хотели %s затем %s в начале, получили %v", first.slug, second.slug, got[:8])
	}
	if pos(a.slug) != 2 || pos(e.slug) != 3 || pos(d.slug) != 4 {
		t.Fatalf("квалифицированные: хотели %s, %s, %s на местах 2–4, получили %v", a.slug, e.slug, d.slug, got[:8])
	}
	// 1 голос 5.0 не выше 50 голосов 4.8; 2 голоса 5.0 тоже после квалифицированных.
	for _, s := range []string{b.slug, g.slug, z.slug} {
		if pos(s) < 5 {
			t.Fatalf("%s с недостаточным числом оценок оказался среди квалифицированных: %v", s, got[:8])
		}
	}
	// Z без учтённых оценок — в хвосте группы «ниже порога», вместе с остальными без рейтинга, не в топе.
	if pos(z.slug) < pos(d.slug) {
		t.Fatalf("оценки отключённых зрителей подняли %s выше квалифицированных", z.slug)
	}

	// Относительный порядок ниже порога — как у sort=new (published_at DESC, id DESC), без средней по 1–2 голосам.
	news := slugList(allCatalogCards(t, svc, catalog.Query{Sort: "new"}))
	unqualWant := unqualifiedOrder(news, map[string]bool{first.slug: true, second.slug: true, a.slug: true, e.slug: true, d.slug: true})
	unqualGot := got[5:]
	if !slices.Equal(unqualGot, unqualWant) {
		t.Fatalf("ниже порога: получили %v, хотели как «Новые»: %v", unqualGot, unqualWant)
	}

	// Сочетание с фильтром kind: те же правила, только выбранный тип, пагинация стыкуется.
	kind := a.kind
	var kindSlugs []string
	for _, x := range titles {
		if x.kind == kind {
			kindSlugs = append(kindSlugs, x.slug)
		}
	}
	filt := allCatalogCards(t, svc, catalog.Query{Sort: catalog.SortRating, Kind: kind})
	if len(filt) != len(kindSlugs) {
		t.Fatalf("фильтр kind=%s: %d карточек, опубликовано %d", kind, len(filt), len(kindSlugs))
	}
	for _, c := range filt {
		if !slices.Contains(kindSlugs, c.Slug) {
			t.Fatalf("фильтр kind=%s вернул чужой тайтл %s", kind, c.Slug)
		}
	}
	// Относительный порядок отфильтрованных совпадает с полным списком.
	var wantFiltered []string
	for _, s := range got {
		if slices.Contains(kindSlugs, s) {
			wantFiltered = append(wantFiltered, s)
		}
	}
	if !slices.Equal(slugList(filt), wantFiltered) {
		t.Fatalf("фильтр+sort=rating: %v, хотели %v", slugList(filt), wantFiltered)
	}

	// Пагинация: страница 1 (24) + страница 2 продолжают тот же порядок без пересечений.
	p1, err := svc.List(ctx, catalog.Query{Sort: catalog.SortRating, Page: 1})
	if err != nil {
		t.Fatal(err)
	}
	p2, err := svc.List(ctx, catalog.Query{Sort: catalog.SortRating, Page: 2})
	if err != nil {
		t.Fatal(err)
	}
	if p1.Total != 30 || len(p1.Cards) != 24 || len(p2.Cards) != 6 {
		t.Fatalf("пагинация: total=%d p1=%d p2=%d", p1.Total, len(p1.Cards), len(p2.Cards))
	}
	joined := append(slugList(p1.Cards), slugList(p2.Cards)...)
	if !slices.Equal(joined, got) {
		t.Fatalf("страницы не стыкуются:\n%v\n%v", joined, got)
	}

	// Флаг выключен: sort=rating подменяется на new, порядок как у «Новые».
	off := catalog.Service{Q: db.New(pool), Ratings: false}
	offCards := allCatalogCards(t, off, catalog.Query{Sort: catalog.SortRating})
	if !slices.Equal(slugList(offCards), news) {
		t.Fatalf("флаг выкл: sort=rating не совпал с new")
	}
}

func TestCatalogRatingSortPlan(t *testing.T) {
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

	explain := func(sort string) string {
		t.Helper()
		q := `EXPLAIN (COSTS OFF) SELECT a.id, a.slug, a.title, a.kind, a.year, a.age_rating, a.release_status
FROM anime a
LEFT JOIN LATERAL (
  SELECT count(*)::int AS votes, avg(r.score)::float8 AS avg_score
  FROM anime_ratings r
  JOIN viewer_users v ON v.id = r.user_id AND NOT v.disabled
  WHERE r.anime_id = a.id AND $1 = 'rating'
) rs ON TRUE
WHERE a.status = 'published'
ORDER BY
  CASE WHEN $1 = 'year'  THEN a.year  END DESC,
  CASE WHEN $1 = 'title' THEN a.title END ASC,
  CASE WHEN $1 = 'rating' THEN
    CASE WHEN COALESCE(rs.votes, 0) >= $2 THEN 0 ELSE 1 END
  END ASC,
  CASE WHEN $1 = 'rating' AND COALESCE(rs.votes, 0) >= $2 THEN rs.avg_score END DESC NULLS LAST,
  CASE WHEN $1 = 'rating' AND COALESCE(rs.votes, 0) >= $2 THEN rs.votes END DESC NULLS LAST,
  a.published_at DESC, a.id DESC
LIMIT 24 OFFSET 0`
		r, err := pool.Query(ctx, q, sort, rating.MinShown)
		if err != nil {
			t.Fatal(err)
		}
		defer r.Close()
		var b strings.Builder
		for r.Next() {
			var line string
			if err := r.Scan(&line); err != nil {
				t.Fatal(err)
			}
			b.WriteString(line)
			b.WriteByte('\n')
		}
		return b.String()
	}

	ratingPlan := explain("rating")
	if !strings.Contains(ratingPlan, "anime_ratings_anime_idx") && !strings.Contains(ratingPlan, "anime_ratings") {
		t.Fatalf("sort=rating не обращается к оценкам:\n%s", ratingPlan)
	}
	newPlan := explain("new")
	// При sort=new одноразовый фильтр отключает чтение anime_ratings.
	if strings.Contains(newPlan, "anime_ratings") && !strings.Contains(strings.ToLower(newPlan), "one-time filter") && !strings.Contains(newPlan, "Result") {
		t.Fatalf("sort=new, похоже, читает оценки без отключения:\n%s", newPlan)
	}
}

func allCatalogCards(t *testing.T, svc catalog.Service, q catalog.Query) []view.Card {
	t.Helper()
	ctx := context.Background()
	var out []view.Card
	q.Page = 1
	for {
		l, err := svc.List(ctx, q)
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, l.Cards...)
		if len(out) >= l.Total {
			return out
		}
		q.Page++
		if q.Page > catalog.MaxPage {
			t.Fatal("слишком много страниц")
		}
	}
}

func slugList(cards []view.Card) []string {
	out := make([]string, len(cards))
	for i, c := range cards {
		out[i] = c.Slug
	}
	return out
}

func unqualifiedOrder(news []string, qualified map[string]bool) []string {
	var out []string
	for _, s := range news {
		if !qualified[s] {
			out = append(out, s)
		}
	}
	return out
}
