package migtest

import (
	"context"
	"os"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"goanime/internal/db"
	"goanime/internal/democatalog"
	"goanime/internal/manage"
	"goanime/internal/poster"
)

func TestDemoCatalogSeedAndPurge(t *testing.T) {
	ctx := context.Background()
	url := migratedAsOwner(t)
	owner, err := pgxpool.New(ctx, asRole(t, url, migratorRole))
	if err != nil {
		t.Fatal(err)
	}
	defer owner.Close()
	if _, err := owner.Exec(ctx, `UPDATE kill_switches SET enabled = true WHERE name = 'publication'`); err != nil {
		t.Fatal(err)
	}
	app, err := pgxpool.New(ctx, asRole(t, url, appRole))
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	dir := t.TempDir()
	st, err := poster.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	s := manage.Service{DB: app, Posters: st}
	who := manage.Actor{Name: "cli:tester"}

	// Посторонний тайтл не должен попасть под purge.
	keep, err := s.CreateAnime(ctx, who, manage.AnimeInput{
		Slug: "test-keep", Title: "Оставить", Synopsis: "Не демо", Kind: "ona", Year: "2026", AgeRating: "18+", ReleaseStatus: "completed",
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SetAnimePublished(ctx, who, keep, true); err != nil {
		t.Fatal(err)
	}

	created, updated, items, err := democatalog.Seed(ctx, s, who)
	if err != nil {
		t.Fatal(err)
	}
	if created != len(democatalog.Titles) || updated != 0 || len(items) != len(democatalog.Titles) {
		t.Fatalf("первый seed: created=%d updated=%d items=%d", created, updated, len(items))
	}
	created, updated, items, err = democatalog.Seed(ctx, s, who)
	if err != nil {
		t.Fatal(err)
	}
	if created != 0 || updated != len(democatalog.Titles) || len(items) != len(democatalog.Titles) {
		t.Fatalf("повторный seed: created=%d updated=%d items=%d", created, updated, len(items))
	}

	q := db.New(app)
	list, err := democatalog.List(ctx, q)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != len(democatalog.Titles) {
		t.Fatalf("список: %d", len(list))
	}
	want := map[string]bool{}
	for _, tle := range democatalog.Titles {
		want[tle.Slug] = true
	}
	for _, it := range list {
		if !want[it.Slug] {
			t.Fatalf("лишний в списке: %s", it.Slug)
		}
		if it.Status != "published" {
			t.Fatalf("%s статус %s", it.Slug, it.Status)
		}
		delete(want, it.Slug)
		a, err := q.GetPublishedAnimeBySlug(ctx, it.Slug)
		if err != nil {
			t.Fatalf("не виден в каталоге %s: %v", it.Slug, err)
		}
		if !strings.HasPrefix(a.Synopsis, "Демо.") || a.AgeRating != "18+" {
			t.Fatalf("%s поля: synopsis/age", it.Slug)
		}
		var eps, rights int
		var hasPoster bool
		if err := app.QueryRow(ctx, `SELECT
			(SELECT count(*) FROM episodes WHERE anime_id = $1),
			(SELECT count(*) FROM content_rights WHERE anime_id = $1),
			(poster_key IS NOT NULL AND poster_key <> '')
			FROM anime WHERE id = $1`, a.ID).Scan(&eps, &rights, &hasPoster); err != nil {
			t.Fatal(err)
		}
		if eps != 0 || rights != 0 || !hasPoster {
			t.Fatalf("%s: серии=%d права=%d постер=%v", it.Slug, eps, rights, hasPoster)
		}
	}
	if len(want) != 0 {
		t.Fatalf("нет в списке: %v", want)
	}

	n, purged, err := democatalog.Purge(ctx, s, who)
	if err != nil {
		t.Fatal(err)
	}
	if n != len(democatalog.Titles) || len(purged) != n {
		t.Fatalf("purge: %d", n)
	}
	left, err := democatalog.List(ctx, q)
	if err != nil || len(left) != 0 {
		t.Fatalf("после purge осталось %d %v", len(left), err)
	}
	if _, err := q.GetPublishedAnimeBySlug(ctx, "test-keep"); err != nil {
		t.Fatalf("посторонний тайтл удалён: %v", err)
	}
	// Постерные файлы демо удалены DeleteAnime; каталог temp может содержать только ключ test-keep, если у него не было постера.
	ents, _ := os.ReadDir(dir)
	for _, e := range ents {
		if strings.HasPrefix(e.Name(), ".") {
			continue
		}
		t.Fatalf("после purge остался файл постера %s", e.Name())
	}
}
