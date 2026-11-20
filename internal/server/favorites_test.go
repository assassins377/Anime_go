package server

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"testing"

	"goanime/internal/favorite"
	"goanime/internal/flags"
	"goanime/web/view"
)

var favoritesOnFlags = flags.File{CurrentLevel: "L3", Flags: map[string]flags.Flag{
	"favorites":       {Level: "L3", Default: true},
	"public_profiles": {Level: "L3", Default: true},
	"auth_ui":         {Default: true},
}}

type fakeFavorites struct {
	mu     sync.Mutex
	on     map[int64]map[string]bool // user -> slug
	pub    map[int64]bool
	public []view.Card
}

func (f *fakeFavorites) Toggle(_ context.Context, userID int64, slug string) (bool, error) {
	if slug != "lantern" {
		return false, favorite.ErrNotFound
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.on == nil {
		f.on = map[int64]map[string]bool{}
	}
	if f.on[userID] == nil {
		f.on[userID] = map[string]bool{}
	}
	next := !f.on[userID][slug]
	if next {
		f.on[userID][slug] = true
	} else {
		delete(f.on[userID], slug)
	}
	return next, nil
}

func (f *fakeFavorites) Favorited(_ context.Context, userID, animeID int64) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if animeID != 1 {
		return false, nil
	}
	return f.on[userID]["lantern"], nil
}

func (f *fakeFavorites) List(_ context.Context, userID int64, _ string, _ int64, _ int32) ([]favorite.Item, int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if !f.on[userID]["lantern"] {
		return nil, 0, nil
	}
	return []favorite.Item{{ID: 10, Card: view.Card{Slug: "lantern", Title: "Фонарь", CoverURL: "/poster", Year: 2021, AgeRating: "18+"}}}, 0, nil
}

func (f *fakeFavorites) ListPublic(_ context.Context, publicID, _ string, _ int64, _ int32) ([]favorite.Item, int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	_ = publicID
	items := make([]favorite.Item, 0, len(f.public))
	for i, c := range f.public {
		items = append(items, favorite.Item{ID: int64(i + 1), Card: c})
	}
	return items, 0, nil
}

func (f *fakeFavorites) PublicPref(_ context.Context, userID int64) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.pub[userID], nil
}

func (f *fakeFavorites) SetPublic(_ context.Context, userID int64, on bool) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.pub == nil {
		f.pub = map[int64]bool{}
	}
	f.pub[userID] = on
	return nil
}

func favoritesClient(t *testing.T, on bool) (*adminClient, *fakeViewers, *fakeFavorites) {
	t.Helper()
	ff := &fakeFavorites{on: map[int64]map[string]bool{}, pub: map[int64]bool{}}
	c, fv := viewerClient(t, func(d *Deps) {
		d.Pages = followPages{}
		if on {
			d.Flags = favoritesOnFlags
			d.Favorites = ff
		}
	})
	return c, fv, ff
}

func TestFavoritesFlagOffNoRoutesOrUI(t *testing.T) {
	c, fv, ff := favoritesClient(t, false)
	fv.add("a@example.com", "correct horse battery")
	c.viewerLogin("a@example.com", "correct horse battery", "")
	tok := csrfFrom(t, c.get("/account").Body.String())
	if r := c.post("/account/favorites/lantern", url.Values{"_csrf": {tok}}, nil); r.Code != http.StatusNotFound {
		t.Fatalf("флаг выключен: POST favorites → %d", r.Code)
	}
	if r := c.get("/account/favorites"); r.Code != http.StatusNotFound {
		t.Fatalf("флаг выключен: GET favorites → %d", r.Code)
	}
	b := c.get("/anime/lantern").Body.String()
	for _, s := range []string{"В избранное", "В избранном", "/account/favorites/", "title-favorite"} {
		if strings.Contains(b, s) {
			t.Errorf("флаг выключен: на странице %q", s)
		}
	}
	if strings.Contains(c.get("/account").Body.String(), "Открыть избранное") {
		t.Fatal("ссылка избранного при выключенном флаге")
	}
	if len(ff.on) != 0 {
		t.Fatal("избранное записано при выключенном флаге")
	}
}

func TestFavoritesHTTP(t *testing.T) {
	c, fv, ff := favoritesClient(t, true)
	fv.add("a@example.com", "correct horse battery")

	g := c.get("/anime/lantern")
	gb := g.Body.String()
	if !strings.Contains(gb, "Войдите, чтобы добавить") || !strings.Contains(gb, `/account/login?next=%2Fanime%2Flantern`) {
		t.Fatalf("гость без приглашения войти:\n%s", gb)
	}
	if strings.Contains(gb, `action="/account/favorites/lantern"`) {
		t.Fatal("гостю форма избранного")
	}
	if r := c.post("/account/favorites/lantern", url.Values{}, nil); r.Code != http.StatusForbidden {
		t.Fatalf("гость без CSRF: %d", r.Code)
	}

	if r := c.get("/account/favorites"); r.Code != http.StatusSeeOther || !strings.Contains(r.Header().Get("Location"), "/account/login") {
		t.Fatalf("гость на список: %d %s", r.Code, r.Header().Get("Location"))
	}

	c.viewerLogin("a@example.com", "correct horse battery", "")
	r := c.get("/anime/lantern")
	b := r.Body.String()
	if !strings.Contains(b, ">В избранное<") || !strings.Contains(b, `action="/account/favorites/lantern"`) {
		t.Fatalf("кнопка избранного:\n%s", b)
	}
	tok := csrfFrom(t, b)
	if r := c.post("/account/favorites/lantern", url.Values{}, nil); r.Code != http.StatusForbidden {
		t.Fatalf("без CSRF: %d", r.Code)
	}
	pr := c.post("/account/favorites/lantern", url.Values{"_csrf": {tok}}, nil)
	if pr.Code != http.StatusSeeOther || pr.Header().Get("Location") != "/anime/lantern?ok=favorited" {
		t.Fatalf("добавление: %d %s", pr.Code, pr.Header().Get("Location"))
	}
	uid := fv.ids["a@example.com"]
	ff.mu.Lock()
	on := ff.on[uid]["lantern"]
	ff.mu.Unlock()
	if !on {
		t.Fatal("избранное не записано")
	}

	b2 := c.get("/anime/lantern?ok=favorited").Body.String()
	if !strings.Contains(b2, ">В избранном<") || !strings.Contains(b2, "Тайтл добавлен в избранное") {
		t.Fatalf("кнопка в избранном:\n%s", b2)
	}

	list := c.get("/account/favorites")
	if list.Code != http.StatusOK {
		t.Fatalf("список: %d", list.Code)
	}
	if cc := list.Header().Get("Cache-Control"); !strings.Contains(cc, "no-store") {
		t.Fatalf("Cache-Control: %s", cc)
	}
	lb := list.Body.String()
	if !strings.Contains(lb, "Избранное") || !strings.Contains(lb, "/anime/lantern") || !strings.Contains(lb, `src="/poster"`) {
		t.Fatalf("список без постера:\n%s", lb)
	}
	if !strings.Contains(lb, "Показывать избранное в публичном профиле") {
		t.Fatal("нет переключателя приватности")
	}

	tok2 := csrfFrom(t, lb)
	ur := c.post("/account/favorites/lantern", url.Values{"_csrf": {tok2}, "from": {"list"}}, nil)
	if ur.Code != http.StatusSeeOther || ur.Header().Get("Location") != "/account/favorites?ok=unfavorited" {
		t.Fatalf("удаление из списка: %d %s", ur.Code, ur.Header().Get("Location"))
	}

	tok3 := csrfFrom(t, c.get("/account/favorites").Body.String())
	if r := c.post("/account/favorites/privacy", url.Values{"_csrf": {tok3}, "public": {"1"}}, nil); r.Code != http.StatusSeeOther || r.Header().Get("Location") != "/account/favorites?ok=privacy" {
		t.Fatalf("приватность: %d %s", r.Code, r.Header().Get("Location"))
	}
	ff.mu.Lock()
	pub := ff.pub[uid]
	ff.mu.Unlock()
	if !pub {
		t.Fatal("переключатель не сохранился")
	}

	if r := c.post("/account/favorites/no-such", url.Values{"_csrf": {csrfFrom(t, c.get("/account").Body.String())}}, nil); r.Code != http.StatusNotFound {
		t.Fatalf("неизвестный slug: %d", r.Code)
	}

	ab := c.get("/account").Body.String()
	if !strings.Contains(ab, `href="/account/favorites"`) {
		t.Fatalf("нет ссылки в аккаунте:\n%s", ab)
	}
}

func TestFavoritesPublicProfileBlock(t *testing.T) {
	c, fv, ff := favoritesClient(t, true)
	fv.add("a@example.com", "correct horse battery")
	c.viewerLogin("a@example.com", "correct horse battery", "")
	tok := csrfFrom(t, c.get("/account").Body.String())
	if r := c.post("/account/profile", url.Values{"_csrf": {tok}, "public": {"1"}, "bio": {""}}, nil); r.Code != http.StatusSeeOther {
		t.Fatalf("открыть профиль: %d", r.Code)
	}
	code := fv.profID["a@example.com"]
	if code == "" {
		t.Fatal("нет public_id")
	}

	// Профиль открыт, избранное скрыто — блока нет, 200.
	body := c.get("/u/" + code).Body.String()
	if strings.Contains(body, `id="profile-fav-h"`) || strings.Contains(body, "/anime/lantern") {
		t.Fatalf("скрытое избранное на профиле:\n%s", body)
	}

	fv.mu.Lock()
	if fv.favPub == nil {
		fv.favPub = map[string]bool{}
	}
	fv.favPub["a@example.com"] = true
	fv.mu.Unlock()
	ff.mu.Lock()
	ff.public = []view.Card{{Slug: "lantern", Title: "Фонарь", CoverURL: "/poster", Year: 2021}}
	ff.mu.Unlock()

	shown := c.get("/u/" + code)
	if shown.Code != http.StatusOK {
		t.Fatalf("профиль: %d", shown.Code)
	}
	sb := shown.Body.String()
	if !strings.Contains(sb, `id="profile-fav-h"`) || !strings.Contains(sb, "/anime/lantern") || !strings.Contains(sb, `src="/poster"`) {
		t.Fatalf("нет блока избранного:\n%s", sb)
	}

	// Скрытый профиль — тот же 404, без утечки списка.
	fv.mu.Lock()
	fv.profOn["a@example.com"] = false
	fv.mu.Unlock()
	hidden := c.get("/u/" + code)
	if hidden.Code != http.StatusNotFound {
		t.Fatalf("скрытый профиль: %d", hidden.Code)
	}
	if strings.Contains(hidden.Body.String(), "Фонарь") {
		t.Fatal("тайтл в 404 скрытого профиля")
	}
}

func TestFavoritesRateLimit(t *testing.T) {
	c, fv, _ := favoritesClient(t, true)
	fv.add("a@example.com", "correct horse battery")
	c.viewerLogin("a@example.com", "correct horse battery", "")
	tok := csrfFrom(t, c.get("/anime/lantern").Body.String())
	var last int
	for i := 0; i < favoriteBurst+2; i++ {
		last = c.post("/account/favorites/lantern", url.Values{"_csrf": {tok}}, nil).Code
	}
	if last != http.StatusTooManyRequests {
		t.Fatalf("лимит: последний код %d", last)
	}
}
