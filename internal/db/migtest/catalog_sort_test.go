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

func TestCatalogSortByPopular(t *testing.T) {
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

	svc := catalog.Service{Q: db.New(pool), Popular: true}
	news := allCatalogCards(t, catalog.Service{Q: db.New(pool)}, catalog.Query{Sort: "new"})
	if len(news) < 8 {
		t.Fatalf("нужно не меньше 8 опубликованных тайтлов, есть %d", len(news))
	}

	idOf := map[string]int64{}
	rows, err := pool.Query(ctx, `SELECT slug, id FROM anime WHERE status = 'published'`)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var slug string
		var id int64
		if err := rows.Scan(&slug, &id); err != nil {
			t.Fatal(err)
		}
		idOf[slug] = id
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}

	addViews := func(slug string, daysAgo, views int) {
		t.Helper()
		id, ok := idOf[slug]
		if !ok {
			t.Fatalf("нет тайтла %s", slug)
		}
		if _, err := pool.Exec(ctx, `INSERT INTO anime_view_daily (anime_id, day, views)
			VALUES ($1, ((now() AT TIME ZONE 'UTC')::date - $2::int), $3)`, id, daysAgo, views); err != nil {
			t.Fatal(err)
		}
	}
	// news[0] новее news[1] (published_at DESC, id DESC).
	// Окно 30 суток: 0 и 29 входят, 30 — за границей (today-(days-1)).
	addViews(news[1].Slug, 0, 20) // сегодня, 20
	addViews(news[2].Slug, 0, 10)
	addViews(news[2].Slug, 29, 10)  // край окна, сумма 20 — ничья с news[1]
	addViews(news[0].Slug, 15, 5)   // середина окна
	addViews(news[3].Slug, 30, 100) // вне окна, не считается
	// news[4+] без строк — в конце, в порядке «Новые».

	got := allCatalogCards(t, svc, catalog.Query{Sort: catalog.SortPopular})
	if len(got) != len(news) {
		t.Fatalf("популярность: %d карточек, у new %d", len(got), len(news))
	}
	wantHead := []string{news[1].Slug, news[2].Slug, news[0].Slug}
	if !slices.Equal(slugList(got[:3]), wantHead) {
		t.Fatalf("голова: %v, хотели %v", slugList(got[:3]), wantHead)
	}
	wantTail := slugList(news[3:])
	if !slices.Equal(slugList(got[3:]), wantTail) {
		t.Fatalf("хвост без просмотров за окно: %v, хотели %v", slugList(got[3:]), wantTail)
	}

	// Пагинация LIMIT/OFFSET: две страницы по 3 без пересечений, склейка = полный порядок.
	q := db.New(pool)
	page := func(off int32) []string {
		t.Helper()
		rows, err := q.ListCatalog(ctx, db.ListCatalogParams{
			Sort: catalog.SortPopular, SortEn: false, MinShown: 3, PopularDays: int32(catalog.PopularDays), Lim: 3, Off: off,
		})
		if err != nil {
			t.Fatal(err)
		}
		out := make([]string, len(rows))
		for i, r := range rows {
			out[i] = r.Slug
		}
		return out
	}
	p1, p2 := page(0), page(3)
	if len(p1) != 3 || len(p2) != 3 {
		t.Fatalf("страницы: %v / %v", p1, p2)
	}
	for _, s := range p1 {
		if slices.Contains(p2, s) {
			t.Fatalf("пересечение страниц: %v и %v", p1, p2)
		}
	}
	if !slices.Equal(append(slices.Clone(p1), p2...), slugList(got[:6])) {
		t.Fatalf("склейка страниц %v %v != %v", p1, p2, slugList(got[:6]))
	}

	offSvc := catalog.Service{Q: db.New(pool)}
	fallback := allCatalogCards(t, offSvc, catalog.Query{Sort: catalog.SortPopular})
	if !slices.Equal(slugList(fallback), slugList(news)) {
		t.Fatalf("флаг выкл: sort=popular не совпал с new: %v vs %v", slugList(fallback), slugList(news))
	}

	explain := func(sort string) string {
		t.Helper()
		const q = `EXPLAIN (COSTS OFF)
SELECT a.id FROM anime a
LEFT JOIN LATERAL (
  SELECT COALESCE(SUM(d.views), 0)::bigint AS views
  FROM anime_view_daily d
  WHERE d.anime_id = a.id AND $1 = 'popular'
    AND d.day >= ((now() AT TIME ZONE 'UTC')::date - 29)
) pv ON TRUE
WHERE a.status = 'published'
ORDER BY
  CASE WHEN $1 = 'popular' THEN COALESCE(pv.views, 0) END DESC,
  a.published_at DESC, a.id DESC
LIMIT 24 OFFSET 0`
		r, err := pool.Query(ctx, q, sort)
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
	popPlan := explain("popular")
	if !strings.Contains(popPlan, "anime_view_daily") {
		t.Fatalf("sort=popular не обращается к просмотрам:\n%s", popPlan)
	}
	newPlan := explain("new")
	if strings.Contains(newPlan, "anime_view_daily") && !strings.Contains(strings.ToLower(newPlan), "one-time filter") && !strings.Contains(newPlan, "Result") {
		t.Fatalf("sort=new, похоже, читает просмотры без отключения:\n%s", newPlan)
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
