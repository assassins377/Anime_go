package migtest

import (
	"context"
	"errors"
	"strings"
	"testing"

	dbfiles "goanime/db"
	"goanime/internal/db"
	"goanime/internal/favorite"
	"goanime/internal/i18n"

	"github.com/jackc/pgx/v5/pgxpool"
)

func TestFavoritesAsAppRole(t *testing.T) {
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
		VALUES ('draft-fav', 'Черновик', 'tv', 2024, '18+', 'draft', 'ongoing')`); err != nil {
		t.Fatal(err)
	}
	// JP-only title
	var jpID int64
	var jpSlug string
	if err := owner.QueryRow(ctx, `INSERT INTO anime (slug, title, kind, year, age_rating, status, release_status, published_at)
		VALUES ('jp-only-fav', 'Только Япония', 'tv', 2024, '18+', 'published', 'completed', now()) RETURNING id, slug`).Scan(&jpID, &jpSlug); err != nil {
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
		VALUES ('fav-a@example.com', $1, now(), true, 'aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa') RETURNING id`, hash).Scan(&uidA); err != nil {
		t.Fatal(err)
	}
	if err := owner.QueryRow(ctx, `INSERT INTO viewer_users (email, password_hash, email_confirmed_at)
		VALUES ('fav-b@example.com', $1, now()) RETURNING id`, hash).Scan(&uidB); err != nil {
		t.Fatal(err)
	}

	var pubDefault bool
	if err := app.QueryRow(ctx, `SELECT favorites_public FROM viewer_users WHERE id = $1`, uidA).Scan(&pubDefault); err != nil {
		t.Fatal(err)
	}
	if pubDefault {
		t.Fatal("favorites_public должен быть false по умолчанию")
	}

	svc := &favorite.Service{DB: app}
	on, err := svc.Toggle(ctx, uidA, pubSlug)
	if err != nil || !on {
		t.Fatalf("добавить: %v %v", on, err)
	}
	have, err := svc.Favorited(ctx, uidA, pubID)
	if err != nil || !have {
		t.Fatalf("избранное: %v %v", have, err)
	}
	// Повтор — снять.
	on, err = svc.Toggle(ctx, uidA, pubSlug)
	if err != nil || on {
		t.Fatalf("убрать: %v %v", on, err)
	}

	// Неопубликованный — не найден.
	if _, err := svc.Toggle(ctx, uidA, "draft-fav"); !errors.Is(err, favorite.ErrNotFound) {
		t.Fatalf("черновик: %v", err)
	}

	var followed int
	hook := func(ctx context.Context, q *db.Queries, userID, animeID int64) error {
		followed++
		return q.FollowAnime(ctx, db.FollowAnimeParams{ViewerID: userID, AnimeID: animeID})
	}
	svc.FollowOnAdd = hook
	if on, err = svc.Toggle(ctx, uidA, pubSlug); err != nil || !on {
		t.Fatalf("добавить с подпиской: %v %v", on, err)
	}
	if followed != 1 {
		t.Fatalf("подписка не создана: %d", followed)
	}
	var nFollow int
	if err := app.QueryRow(ctx, `SELECT count(*) FROM anime_follows WHERE viewer_id = $1 AND anime_id = $2`, uidA, pubID).Scan(&nFollow); err != nil || nFollow != 1 {
		t.Fatalf("follows: %d %v", nFollow, err)
	}
	// Повторное добавление (уже в избранном — это удаление) не снимает подписку.
	if on, err = svc.Toggle(ctx, uidA, pubSlug); err != nil || on {
		t.Fatalf("убрать снова: %v %v", on, err)
	}
	if err := app.QueryRow(ctx, `SELECT count(*) FROM anime_follows WHERE viewer_id = $1 AND anime_id = $2`, uidA, pubID).Scan(&nFollow); err != nil || nFollow != 1 {
		t.Fatalf("подписка снята вместе с избранным: %d %v", nFollow, err)
	}
	// Без хука подписка не создаётся (флаг писем выключен).
	svc.FollowOnAdd = nil
	var uidNoHook int64
	if err := owner.QueryRow(ctx, `INSERT INTO viewer_users (email, password_hash, email_confirmed_at)
		VALUES ('fav-c@example.com', $1, now()) RETURNING id`, hash).Scan(&uidNoHook); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Toggle(ctx, uidNoHook, pubSlug); err != nil {
		t.Fatal(err)
	}
	var nNo int
	if err := app.QueryRow(ctx, `SELECT count(*) FROM anime_follows WHERE viewer_id = $1`, uidNoHook).Scan(&nNo); err != nil || nNo != 0 {
		t.Fatalf("подписка без флага: %d %v", nNo, err)
	}

	// Снова добавить оба тайтла и проверить фильтр прав / публикации.
	if _, err := svc.Toggle(ctx, uidA, pubSlug); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Toggle(ctx, uidA, jpSlug); err != nil {
		t.Fatal(err)
	}
	// Можно добавить в избранное без прав (страница тайтла видна), но список для US скрывает JP.
	items, _, err := svc.List(ctx, uidA, "US", 0, 24)
	if err != nil {
		t.Fatal(err)
	}
	if slugs := favSlugs(items); strings.Join(slugs, ",") != pubSlug {
		t.Fatalf("список US: %v", slugs)
	}
	itemsJP, _, err := svc.List(ctx, uidA, "JP", 0, 24)
	if err != nil {
		t.Fatal(err)
	}
	got := favSlugs(itemsJP)
	if !contains(got, pubSlug) || !contains(got, jpSlug) {
		t.Fatalf("список JP: %v", got)
	}

	// Публичный список скрыт, пока favorites_public = false.
	pub, next, err := svc.ListPublic(ctx, "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", "JP", 0, 24)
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
	pub, _, err = svc.ListPublic(ctx, "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", "US", 0, 24)
	if err != nil {
		t.Fatal(err)
	}
	if slugs := favSlugs(pub); strings.Join(slugs, ",") != pubSlug {
		t.Fatalf("публичный US: %v", slugs)
	}
	// Чужой зритель не видит через List.
	other, _, err := svc.List(ctx, uidB, "JP", 0, 24)
	if err != nil || len(other) != 0 {
		t.Fatalf("чужой список: %d %v", len(other), err)
	}

	// Ключевая пагинация: добавим ещё опубликованные с WW и lim=1.
	var extra int64
	var extraSlug string
	if err := owner.QueryRow(ctx, `INSERT INTO anime (slug, title, kind, year, age_rating, status, release_status, published_at)
		VALUES ('fav-extra', 'Ещё один', 'tv', 2023, '18+', 'published', 'completed', now()) RETURNING id, slug`).Scan(&extra, &extraSlug); err != nil {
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
	page2, next2, err := svc.List(ctx, uidA, "US", nextID, 1)
	if err != nil || len(page2) != 1 {
		t.Fatalf("стр.2: %d %v", len(page2), err)
	}
	if page1[0].ID == page2[0].ID {
		t.Fatal("пагинация вернула тот же id")
	}
	if next2 != 0 && page2[0].Card.Slug == page1[0].Card.Slug {
		t.Fatal("повтор slug")
	}

	// Приложение не может UPDATE строку избранного целиком (нет GRANT UPDATE).
	if _, err := app.Exec(ctx, `UPDATE viewer_favorites SET created_at = now() WHERE viewer_id = $1`, uidA); err == nil {
		t.Fatal("приложение не должно обновлять viewer_favorites")
	}
}

func favSlugs(items []favorite.Item) []string {
	out := make([]string, 0, len(items))
	for _, it := range items {
		out = append(out, it.Card.Slug)
	}
	return out
}

func contains(ss []string, want string) bool {
	for _, s := range ss {
		if s == want {
			return true
		}
	}
	return false
}
