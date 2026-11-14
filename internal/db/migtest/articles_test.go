package migtest

import (
	"context"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	dbfiles "goanime/db"
	"goanime/internal/article"
)

// TestArticlesVisibilityAndGrants — публично видна только published с published_at <= now();
// черновик, будущее расписание и архив дают ErrNotFound. Рантайм-роль не удаляет статьи.
func TestArticlesVisibilityAndGrants(t *testing.T) {
	ctx := context.Background()
	u := migratedAsOwner(t)
	mig, err := pgxpool.New(ctx, asRole(t, u, migratorRole))
	if err != nil {
		t.Fatal(err)
	}
	defer mig.Close()
	if _, err := mig.Exec(ctx, dbfiles.Seed); err != nil {
		t.Fatal(err)
	}
	app, err := pgxpool.New(ctx, asRole(t, u, appRole))
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	var animeID int64
	if err := mig.QueryRow(ctx, `SELECT id FROM anime WHERE status = 'published' ORDER BY id LIMIT 1`).Scan(&animeID); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	if _, err := app.Exec(ctx, `INSERT INTO articles (slug, title, lead, body, anime_id, status, published_at)
		VALUES
		('pub-now', 'Опубликована', 'Анонс', 'Достаточно длинный текст статьи.', $1, 'published', $2),
		('draft-one', 'Черновик', '', 'Достаточно длинный текст статьи.', NULL, 'draft', NULL),
		('sched-later', 'Позже', '', 'Достаточно длинный текст статьи.', NULL, 'published', $3),
		('arch-one', 'Архив', '', 'Достаточно длинный текст статьи.', NULL, 'archived', $2)`,
		animeID, now.Add(-time.Hour), now.Add(24*time.Hour)); err != nil {
		t.Fatal(err)
	}
	svc := article.Service{DB: app}
	if _, err := svc.Get(ctx, "pub-now", 0); err != nil {
		t.Fatalf("опубликованная должна быть видна: %v", err)
	}
	for _, slug := range []string{"draft-one", "sched-later", "arch-one", "no-such"} {
		if _, err := svc.Get(ctx, slug, 0); err != article.ErrNotFound {
			t.Errorf("%s: %v, ждали ErrNotFound", slug, err)
		}
	}
	list, err := svc.List(ctx, article.ListFilter{})
	if err != nil {
		t.Fatal(err)
	}
	if list.Total != 1 || len(list.Items) != 1 || list.Items[0].Slug != "pub-now" {
		t.Fatalf("список: %+v", list)
	}
	if _, err := app.Exec(ctx, `DELETE FROM articles WHERE slug = 'pub-now'`); err == nil {
		t.Fatal("goanime_app смог DELETE articles")
	}
}
