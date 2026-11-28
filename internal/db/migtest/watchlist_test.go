package migtest

import (
	"context"
	"errors"
	"strings"
	"testing"

	"encoding/base64"
	dbfiles "goanime/db"

	"goanime/internal/auth"
	"goanime/internal/i18n"
	"goanime/internal/viewer"
	"goanime/internal/watchlist"

	"github.com/jackc/pgx/v5/pgxpool"
)

func TestWatchlistAsAppRole(t *testing.T) {
	ctx := i18n.With(context.Background(), i18n.RU, "/")
	u := migratedAsOwner(t)
	owner, err := pgxpool.New(ctx, u)
	if err != nil {
		t.Fatal(err)
	}
	defer owner.Close()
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

	var pubID int64
	var pubSlug string
	if err := owner.QueryRow(ctx, `SELECT id, slug FROM anime WHERE status = 'published' ORDER BY id LIMIT 1`).Scan(&pubID, &pubSlug); err != nil {
		t.Fatal(err)
	}
	if _, err := owner.Exec(ctx, `INSERT INTO anime (slug, title, kind, year, age_rating, status, release_status)
		VALUES ('draft-wl', 'Черновик', 'tv', 2024, '18+', 'draft', 'ongoing')`); err != nil {
		t.Fatal(err)
	}
	var jpID int64
	var jpSlug string
	if err := owner.QueryRow(ctx, `INSERT INTO anime (slug, title, kind, year, age_rating, status, release_status, published_at)
		VALUES ('jp-only-wl', 'Только Япония', 'tv', 2024, '18+', 'published', 'completed', now()) RETURNING id, slug`).Scan(&jpID, &jpSlug); err != nil {
		t.Fatal(err)
	}
	if _, err := owner.Exec(ctx, `INSERT INTO content_rights (anime_id, basis, holder, contract_ref, territories, valid_from, state, uses)
		VALUES ($1, 'own', 'Владелец', 'seed', 'WW', '2020-01-01', 'approved', 'stream')`, pubID); err != nil {
		t.Fatal(err)
	}
	if _, err := owner.Exec(ctx, `INSERT INTO content_rights (anime_id, basis, holder, contract_ref, territories, valid_from, state, uses)
		VALUES ($1, 'own', 'Владелец', 'jp', 'JP', '2020-01-01', 'approved', 'stream')`, jpID); err != nil {
		t.Fatal(err)
	}

	hash := "$argon2id$v=19$m=65536,t=1,p=1$c2FsdHNhbHRzYWx0$aGFzaGhhc2hoYXNoaGFzaGhhc2hoYXNoaGFzaGhhc2g"
	var uidA, uidB int64
	if err := owner.QueryRow(ctx, `INSERT INTO viewer_users (email, password_hash, email_confirmed_at, profile_public, public_id)
		VALUES ('wl-a@example.com', $1, now(), true, 'bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb') RETURNING id`, hash).Scan(&uidA); err != nil {
		t.Fatal(err)
	}
	if err := owner.QueryRow(ctx, `INSERT INTO viewer_users (email, password_hash, email_confirmed_at)
		VALUES ('wl-b@example.com', $1, now()) RETURNING id`, hash).Scan(&uidB); err != nil {
		t.Fatal(err)
	}

	var pubDefault bool
	if err := app.QueryRow(ctx, `SELECT watchlist_public FROM viewer_users WHERE id = $1`, uidA).Scan(&pubDefault); err != nil {
		t.Fatal(err)
	}
	if pubDefault {
		t.Fatal("watchlist_public должен быть false по умолчанию")
	}

	svc := &watchlist.Service{DB: app}
	on, err := svc.Toggle(ctx, uidA, pubSlug)
	if err != nil || !on {
		t.Fatalf("добавить: %v %v", on, err)
	}
	have, err := svc.OnList(ctx, uidA, pubID)
	if err != nil || !have {
		t.Fatalf("в списке: %v %v", have, err)
	}
	on, err = svc.Toggle(ctx, uidA, pubSlug)
	if err != nil || on {
		t.Fatalf("убрать: %v %v", on, err)
	}

	if _, err := svc.Toggle(ctx, uidA, "draft-wl"); !errors.Is(err, watchlist.ErrNotFound) {
		t.Fatalf("черновик: %v", err)
	}

	if _, err := svc.Toggle(ctx, uidA, pubSlug); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Toggle(ctx, uidA, jpSlug); err != nil {
		t.Fatal(err)
	}
	items, _, err := svc.List(ctx, uidA, "US", 0, 24)
	if err != nil {
		t.Fatal(err)
	}
	if slugs := wlSlugs(items); strings.Join(slugs, ",") != pubSlug {
		t.Fatalf("список US: %v", slugs)
	}
	itemsJP, _, err := svc.List(ctx, uidA, "JP", 0, 24)
	if err != nil {
		t.Fatal(err)
	}
	got := wlSlugs(itemsJP)
	if !contains(got, pubSlug) || !contains(got, jpSlug) {
		t.Fatalf("список JP: %v", got)
	}

	pub, next, err := svc.ListPublic(ctx, "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb", "JP", 0, 24)
	if err != nil || len(pub) != 0 || next != 0 {
		t.Fatalf("скрытый публичный список: %d %d %v", len(pub), next, err)
	}
	if err := svc.SetPublic(ctx, uidA, true); err != nil {
		t.Fatal(err)
	}
	pref, err := svc.PublicPref(ctx, uidA)
	if err != nil || !pref {
		t.Fatalf("pref: %v %v", pref, err)
	}
	pub, _, err = svc.ListPublic(ctx, "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb", "US", 0, 24)
	if err != nil {
		t.Fatal(err)
	}
	if slugs := wlSlugs(pub); strings.Join(slugs, ",") != pubSlug {
		t.Fatalf("публичный US: %v", slugs)
	}
	other, _, err := svc.List(ctx, uidB, "JP", 0, 24)
	if err != nil || len(other) != 0 {
		t.Fatalf("чужой список: %d %v", len(other), err)
	}

	var extra int64
	var extraSlug string
	if err := owner.QueryRow(ctx, `INSERT INTO anime (slug, title, kind, year, age_rating, status, release_status, published_at)
		VALUES ('wl-extra', 'Ещё один', 'tv', 2023, '18+', 'published', 'completed', now()) RETURNING id, slug`).Scan(&extra, &extraSlug); err != nil {
		t.Fatal(err)
	}
	if _, err := owner.Exec(ctx, `INSERT INTO content_rights (anime_id, basis, holder, contract_ref, territories, valid_from, state, uses)
		VALUES ($1, 'own', 'Владелец', 'ex', 'WW', '2020-01-01', 'approved', 'stream')`, extra); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Toggle(ctx, uidA, extraSlug); err != nil {
		t.Fatal(err)
	}
	page1, nextID, err := svc.List(ctx, uidA, "US", 0, 1)
	if err != nil || len(page1) != 1 || nextID == 0 {
		t.Fatalf("стр.1: %d next=%d %v", len(page1), nextID, err)
	}
	page2, _, err := svc.List(ctx, uidA, "US", nextID, 1)
	if err != nil || len(page2) != 1 {
		t.Fatalf("стр.2: %d %v", len(page2), err)
	}
	if page1[0].ID == page2[0].ID {
		t.Fatal("пагинация вернула тот же id")
	}

	// Прогресс любой серии снимает тайтл со списка (и мешает добавить снова).
	var epID int64
	err = owner.QueryRow(ctx, `SELECT e.id FROM episodes e
		WHERE e.anime_id = $1 AND e.status = 'published' ORDER BY e.id LIMIT 1`, pubID).Scan(&epID)
	if err != nil {
		if err := owner.QueryRow(ctx, `INSERT INTO episodes (anime_id, number, title, status, published_at)
			VALUES ($1, 1, 'Серия 1', 'published', now()) RETURNING id`, pubID).Scan(&epID); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := owner.Exec(ctx, `INSERT INTO media_sources (episode_id, storage_key, size_bytes, container, hls_key, hls_profiles, hls_bytes, hls_at)
		VALUES ($1, $2, 1048576, 'mp4', $3, '480p', 8, now())
		ON CONFLICT (episode_id) DO UPDATE SET hls_key = EXCLUDED.hls_key, hls_profiles = EXCLUDED.hls_profiles, hls_bytes = EXCLUDED.hls_bytes, hls_at = EXCLUDED.hls_at`,
		epID, strings.Repeat("c", 32), strings.Repeat("d", 32)); err != nil {
		t.Fatal(err)
	}
	raw := base64.RawURLEncoding.EncodeToString(make([]byte, 32))
	if _, err := owner.Exec(ctx, `INSERT INTO viewer_sessions (token_hash, user_id, expires_at)
		VALUES ($1, $2, now() + interval '1 hour')`, auth.HashToken(raw), uidA); err != nil {
		t.Fatal(err)
	}
	vs := viewer.Service{DB: app}
	if err := vs.SaveProgress(ctx, raw, epID, 10, 100, "US"); err != nil {
		t.Fatalf("SaveProgress: %v", err)
	}
	have, err = svc.OnList(ctx, uidA, pubID)
	if err != nil || have {
		t.Fatalf("после прогресса должен уйти из списка: %v %v", have, err)
	}
	if _, err := svc.Toggle(ctx, uidA, pubSlug); !errors.Is(err, watchlist.ErrAlreadyWatching) {
		t.Fatalf("повторное добавление при прогрессе: %v", err)
	}

	if _, err := app.Exec(ctx, `UPDATE viewer_watchlist SET created_at = now() WHERE viewer_id = $1`, uidA); err == nil {
		t.Fatal("приложение не должно обновлять viewer_watchlist")
	}
}

func wlSlugs(items []watchlist.Item) []string {
	out := make([]string, 0, len(items))
	for _, it := range items {
		out = append(out, it.Card.Slug)
	}
	return out
}
