package server

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"testing"

	"goanime/internal/flags"
	"goanime/internal/watchlist"
	"goanime/web/view"
)

var watchlistOnFlags = flags.File{CurrentLevel: "L3", Flags: map[string]flags.Flag{
	"watchlist":       {Level: "L3", Default: true},
	"public_profiles": {Level: "L3", Default: true},
	"auth_ui":         {Default: true},
}}

type fakeWatchlist struct {
	mu       sync.Mutex
	on       map[int64]map[string]bool // user -> slug
	pub      map[int64]bool
	public   []view.Card
	watching map[int64]map[string]bool
}

func (f *fakeWatchlist) Toggle(_ context.Context, userID int64, slug string) (bool, error) {
	if slug != "lantern" {
		return false, watchlist.ErrNotFound
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.on == nil {
		f.on = map[int64]map[string]bool{}
	}
	if f.on[userID] == nil {
		f.on[userID] = map[string]bool{}
	}
	if f.on[userID][slug] {
		delete(f.on[userID], slug)
		return false, nil
	}
	if f.watching[userID][slug] {
		return false, watchlist.ErrAlreadyWatching
	}
	f.on[userID][slug] = true
	return true, nil
}

func (f *fakeWatchlist) OnList(_ context.Context, userID, animeID int64) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if animeID != 1 {
		return false, nil
	}
	return f.on[userID]["lantern"], nil
}

func (f *fakeWatchlist) List(_ context.Context, userID int64, _ string, _ int64, _ int32) ([]watchlist.Item, int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if !f.on[userID]["lantern"] {
		return nil, 0, nil
	}
	return []watchlist.Item{{ID: 10, Card: view.Card{Slug: "lantern", Title: "Фонарь", CoverURL: "/poster", Year: 2021, AgeRating: "18+"}}}, 0, nil
}

func (f *fakeWatchlist) ListPublic(_ context.Context, publicID, _ string, _ int64, _ int32) ([]watchlist.Item, int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	_ = publicID
	items := make([]watchlist.Item, 0, len(f.public))
	for i, c := range f.public {
		items = append(items, watchlist.Item{ID: int64(i + 1), Card: c})
	}
	return items, 0, nil
}

func (f *fakeWatchlist) PublicPref(_ context.Context, userID int64) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.pub[userID], nil
}

func (f *fakeWatchlist) SetPublic(_ context.Context, userID int64, on bool) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.pub == nil {
		f.pub = map[int64]bool{}
	}
	f.pub[userID] = on
	return nil
}

func watchlistClient(t *testing.T, on bool) (*adminClient, *fakeViewers, *fakeWatchlist) {
	t.Helper()
	ff := &fakeWatchlist{on: map[int64]map[string]bool{}, pub: map[int64]bool{}}
	c, fv := viewerClient(t, func(d *Deps) {
		d.Pages = followPages{}
		if on {
			d.Flags = watchlistOnFlags
			d.Watchlist = ff
		}
	})
	return c, fv, ff
}

func TestWatchlistFlagOffNoRoutesOrUI(t *testing.T) {
	c, fv, ff := watchlistClient(t, false)
	fv.add("a@example.com", "correct horse battery")
	c.viewerLogin("a@example.com", "correct horse battery", "")
	tok := csrfFrom(t, c.get("/account").Body.String())
	if r := c.post("/account/watchlist/lantern", url.Values{"_csrf": {tok}}, nil); r.Code != http.StatusNotFound {
		t.Fatalf("флаг выключен: POST watchlist → %d", r.Code)
	}
	if r := c.get("/account/watchlist"); r.Code != http.StatusNotFound {
		t.Fatalf("флаг выключен: GET watchlist → %d", r.Code)
	}
	b := c.get("/anime/lantern").Body.String()
	for _, s := range []string{"Буду смотреть", "В «Буду смотреть»", "/account/watchlist/", "title-watchlist"} {
		if strings.Contains(b, s) {
			t.Errorf("флаг выключен: на странице %q", s)
		}
	}
	if strings.Contains(c.get("/account").Body.String(), "Открыть список") {
		t.Fatal("ссылка списка при выключенном флаге")
	}
	if len(ff.on) != 0 {
		t.Fatal("список записан при выключенном флаге")
	}
}

func TestWatchlistHTTP(t *testing.T) {
	c, fv, ff := watchlistClient(t, true)
	fv.add("a@example.com", "correct horse battery")

	g := c.get("/anime/lantern")
	gb := g.Body.String()
	if !strings.Contains(gb, "Войдите, чтобы добавить") || !strings.Contains(gb, `/account/login?next=%2Fanime%2Flantern`) {
		t.Fatalf("гость без приглашения войти:\n%s", gb)
	}
	if strings.Contains(gb, `action="/account/watchlist/lantern"`) {
		t.Fatal("гостю форма списка")
	}
	if r := c.post("/account/watchlist/lantern", url.Values{}, nil); r.Code != http.StatusForbidden {
		t.Fatalf("гость без CSRF: %d", r.Code)
	}

	if r := c.get("/account/watchlist"); r.Code != http.StatusSeeOther || !strings.Contains(r.Header().Get("Location"), "/account/login") {
		t.Fatalf("гость на список: %d %s", r.Code, r.Header().Get("Location"))
	}

	c.viewerLogin("a@example.com", "correct horse battery", "")
	r := c.get("/anime/lantern")
	b := r.Body.String()
	if !strings.Contains(b, ">Буду смотреть<") || !strings.Contains(b, `action="/account/watchlist/lantern"`) {
		t.Fatalf("кнопка списка:\n%s", b)
	}
	tok := csrfFrom(t, b)
	if r := c.post("/account/watchlist/lantern", url.Values{}, nil); r.Code != http.StatusForbidden {
		t.Fatalf("без CSRF: %d", r.Code)
	}
	pr := c.post("/account/watchlist/lantern", url.Values{"_csrf": {tok}}, nil)
	if pr.Code != http.StatusSeeOther || pr.Header().Get("Location") != "/anime/lantern?ok=watchlisted" {
		t.Fatalf("добавление: %d %s", pr.Code, pr.Header().Get("Location"))
	}
	uid := fv.ids["a@example.com"]
	ff.mu.Lock()
	on := ff.on[uid]["lantern"]
	ff.mu.Unlock()
	if !on {
		t.Fatal("список не записан")
	}

	b2 := c.get("/anime/lantern?ok=watchlisted").Body.String()
	if !strings.Contains(b2, ">В «Буду смотреть»<") || !strings.Contains(b2, "Тайтл добавлен в «Буду смотреть»") {
		t.Fatalf("кнопка в списке:\n%s", b2)
	}

	list := c.get("/account/watchlist")
	if list.Code != http.StatusOK {
		t.Fatalf("список: %d", list.Code)
	}
	if cc := list.Header().Get("Cache-Control"); !strings.Contains(cc, "no-store") {
		t.Fatalf("Cache-Control: %s", cc)
	}
	lb := list.Body.String()
	if !strings.Contains(lb, "Буду смотреть") || !strings.Contains(lb, "/anime/lantern") || !strings.Contains(lb, `src="/poster"`) {
		t.Fatalf("список без постера:\n%s", lb)
	}
	if !strings.Contains(lb, "Показывать список «Буду смотреть» в публичном профиле") {
		t.Fatal("нет переключателя приватности")
	}

	tok2 := csrfFrom(t, lb)
	ur := c.post("/account/watchlist/lantern", url.Values{"_csrf": {tok2}, "from": {"list"}}, nil)
	if ur.Code != http.StatusSeeOther || ur.Header().Get("Location") != "/account/watchlist?ok=unwatchlisted" {
		t.Fatalf("удаление из списка: %d %s", ur.Code, ur.Header().Get("Location"))
	}

	tok3 := csrfFrom(t, c.get("/account/watchlist").Body.String())
	if r := c.post("/account/watchlist/privacy", url.Values{"_csrf": {tok3}, "public": {"1"}}, nil); r.Code != http.StatusSeeOther || r.Header().Get("Location") != "/account/watchlist?ok=privacy" {
		t.Fatalf("приватность: %d %s", r.Code, r.Header().Get("Location"))
	}
	ff.mu.Lock()
	pub := ff.pub[uid]
	ff.mu.Unlock()
	if !pub {
		t.Fatal("переключатель не сохранился")
	}

	ff.mu.Lock()
	if ff.watching == nil {
		ff.watching = map[int64]map[string]bool{}
	}
	ff.watching[uid] = map[string]bool{"lantern": true}
	ff.mu.Unlock()
	tok4 := csrfFrom(t, c.get("/anime/lantern").Body.String())
	wr := c.post("/account/watchlist/lantern", url.Values{"_csrf": {tok4}}, nil)
	if wr.Code != http.StatusSeeOther || wr.Header().Get("Location") != "/anime/lantern?ok=watching" {
		t.Fatalf("уже смотрит: %d %s", wr.Code, wr.Header().Get("Location"))
	}
	wb := c.get("/anime/lantern?ok=watching").Body.String()
	if !strings.Contains(wb, "Вы уже начали смотреть") {
		t.Fatalf("нет уведомления «уже смотрит»:\n%s", wb)
	}

	if r := c.post("/account/watchlist/no-such", url.Values{"_csrf": {csrfFrom(t, c.get("/account").Body.String())}}, nil); r.Code != http.StatusNotFound {
		t.Fatalf("неизвестный slug: %d", r.Code)
	}

	ab := c.get("/account").Body.String()
	if !strings.Contains(ab, `href="/account/watchlist"`) {
		t.Fatalf("нет ссылки в аккаунте:\n%s", ab)
	}
}

func TestWatchlistPublicProfileBlock(t *testing.T) {
	c, fv, ff := watchlistClient(t, true)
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

	body := c.get("/u/" + code).Body.String()
	if strings.Contains(body, `id="profile-wl-h"`) || strings.Contains(body, "/anime/lantern") {
		t.Fatalf("скрытый список на профиле:\n%s", body)
	}

	fv.mu.Lock()
	if fv.wlPub == nil {
		fv.wlPub = map[string]bool{}
	}
	fv.wlPub["a@example.com"] = true
	fv.mu.Unlock()
	ff.mu.Lock()
	ff.public = []view.Card{{Slug: "lantern", Title: "Фонарь", CoverURL: "/poster", Year: 2021}}
	ff.mu.Unlock()

	shown := c.get("/u/" + code)
	if shown.Code != http.StatusOK {
		t.Fatalf("профиль: %d", shown.Code)
	}
	sb := shown.Body.String()
	if !strings.Contains(sb, `id="profile-wl-h"`) || !strings.Contains(sb, "/anime/lantern") || !strings.Contains(sb, `src="/poster"`) {
		t.Fatalf("нет блока списка:\n%s", sb)
	}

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

func TestWatchlistRateLimit(t *testing.T) {
	c, fv, _ := watchlistClient(t, true)
	fv.add("a@example.com", "correct horse battery")
	c.viewerLogin("a@example.com", "correct horse battery", "")
	tok := csrfFrom(t, c.get("/anime/lantern").Body.String())
	var last int
	for i := 0; i < watchlistBurst+2; i++ {
		last = c.post("/account/watchlist/lantern", url.Values{"_csrf": {tok}}, nil).Code
	}
	if last != http.StatusTooManyRequests {
		t.Fatalf("лимит: последний код %d", last)
	}
}
