package migtest

import (
	"context"
	"strings"
	"testing"
	"time"

	"goanime/internal/article"
	"goanime/internal/catalog"
	"goanime/internal/db"
	"goanime/internal/i18n"
	"goanime/web/view"
)

func TestSearchFindsGenreAndStudioNameEn(t *testing.T) {
	ctx := context.Background()
	pool := seededPool(t)
	if _, err := pool.Exec(ctx, `UPDATE genres SET name_en = 'Crystal Drama EN' WHERE slug = 'drama'`); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `UPDATE studios SET name_en = 'Northwind Atelier' WHERE slug = 'bones'`); err != nil {
		t.Fatal(err)
	}
	svc := catalog.Service{Q: db.New(pool)}
	for _, q := range []string{"Crystal Drama EN", "Northwind Atelier"} {
		l, err := svc.List(ctx, catalog.Query{Q: q, Sort: "title", Page: 1})
		if err != nil {
			t.Fatal(err)
		}
		if l.Total == 0 || len(l.Cards) == 0 {
			t.Fatalf("поиск по %q пуст: total=%d", q, l.Total)
		}
	}
}

func TestCatalogTitleSortUsesTitleEn(t *testing.T) {
	ctx := context.Background()
	pool := seededPool(t)
	var idA, idB int64
	var slugA, slugB string
	if err := pool.QueryRow(ctx, `SELECT id, slug FROM anime WHERE status = 'published' ORDER BY id LIMIT 1`).Scan(&idA, &slugA); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `SELECT id, slug FROM anime WHERE status = 'published' AND id <> $1 ORDER BY id LIMIT 1`, idA).Scan(&idB, &slugB); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `UPDATE anime SET title = '000-ru-apple', title_en = '000-en-zebra' WHERE id = $1`, idA); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `UPDATE anime SET title = '000-ru-berry', title_en = '000-en-apple' WHERE id = $1`, idB); err != nil {
		t.Fatal(err)
	}
	svc := catalog.Service{Q: db.New(pool)}
	ru, err := svc.List(ctx, catalog.Query{Sort: "title", Page: 1})
	if err != nil {
		t.Fatal(err)
	}
	en, err := svc.List(i18n.WithContent(i18n.With(ctx, i18n.EN, "/catalog"), true), catalog.Query{Sort: "title", Page: 1})
	if err != nil {
		t.Fatal(err)
	}
	index := func(cards []view.Card, slug string) int {
		for i, c := range cards {
			if c.Slug == slug {
				return i
			}
		}
		return -1
	}
	riA, riB := index(ru.Cards, slugA), index(ru.Cards, slugB)
	eiA, eiB := index(en.Cards, slugA), index(en.Cards, slugB)
	if riA < 0 || riB < 0 || eiA < 0 || eiB < 0 {
		t.Fatalf("нет карточек: ru a=%d b=%d en a=%d b=%d", riA, riB, eiA, eiB)
	}
	if riA >= riB {
		t.Fatalf("русский порядок: ждали 000-ru-apple раньше 000-ru-berry: %d %d", riA, riB)
	}
	if eiB >= eiA {
		t.Fatalf("английский порядок: ждали 000-en-apple раньше 000-en-zebra: en a=%d b=%d", eiA, eiB)
	}
}

func TestArticleEnglishFieldsAndLocale(t *testing.T) {
	ctx := context.Background()
	pool := seededPool(t)
	var animeID int64
	if err := pool.QueryRow(ctx, `SELECT id FROM anime WHERE status = 'published' ORDER BY id LIMIT 1`).Scan(&animeID); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	if _, err := pool.Exec(ctx, `INSERT INTO articles (slug, title, title_en, lead, lead_en, body, body_en, status, published_at, anime_id)
		VALUES ('en-article', 'Русский заголовок', 'English Headline', 'Русский анонс', 'English lead', 'Русский текст статьи достаточно длинный.', 'English body of the article is long enough.', 'published', $1, $2)`,
		now.Add(-time.Hour), animeID); err != nil {
		t.Fatal(err)
	}
	svc := article.Service{DB: pool}
	page, err := svc.Get(ctx, "en-article", 0)
	if err != nil {
		t.Fatal(err)
	}
	if page.Title != "Русский заголовок" || !strings.Contains(page.BodyHTML, "Русский текст") {
		t.Fatalf("ru fallback: %+v %s", page.Title, page.BodyHTML)
	}
	enCtx := i18n.WithContent(i18n.With(ctx, i18n.EN, "/"), true)
	page, err = svc.Get(enCtx, "en-article", 0)
	if err != nil {
		t.Fatal(err)
	}
	if page.Title != "English Headline" || page.Lead != "English lead" || !strings.Contains(page.BodyHTML, "English body") {
		t.Fatalf("en content: title=%q lead=%q body=%s", page.Title, page.Lead, page.BodyHTML)
	}

	hash := "$argon2id$v=19$m=65536,t=1,p=1$c2FsdHNhbHRzYWx0$aGFzaGhhc2hoYXNoaGFzaGhhc2hoYXNoaGFzaGhhc2g"
	if _, err := pool.Exec(ctx, `INSERT INTO viewer_users (email, password_hash) VALUES ('locale-user@example.com', $1)`, hash); err != nil {
		t.Fatal(err)
	}
	n, err := db.New(pool).SetViewerLocaleByEmail(ctx, db.SetViewerLocaleByEmailParams{Email: "locale-user@example.com", Locale: "en"})
	if err != nil || n != 1 {
		t.Fatalf("set locale: %d %v", n, err)
	}
	loc, err := db.New(pool).GetViewerLocaleByEmail(ctx, "locale-user@example.com")
	if err != nil || loc != "en" {
		t.Fatalf("get locale: %q %v", loc, err)
	}
}

func TestGenreNameEnFallback(t *testing.T) {
	ctx := context.Background()
	pool := seededPool(t)
	if _, err := pool.Exec(ctx, `UPDATE genres SET name_en = 'Drama EN' WHERE slug = 'drama'`); err != nil {
		t.Fatal(err)
	}
	svc := catalog.Service{Q: db.New(pool)}
	name, err := svc.GenreName(ctx, "drama")
	if err != nil || name != "Драма" {
		t.Fatalf("ru: %q %v", name, err)
	}
	enCtx := i18n.WithContent(i18n.With(ctx, i18n.EN, "/"), true)
	name, err = svc.GenreName(enCtx, "drama")
	if err != nil || name != "Drama EN" {
		t.Fatalf("en: %q %v", name, err)
	}
	off := i18n.With(ctx, i18n.EN, "/")
	name, err = svc.GenreName(off, "drama")
	if err != nil || name != "Драма" {
		t.Fatalf("flag off: %q %v", name, err)
	}
}
