package server

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"testing"

	"goanime/internal/flags"
	"goanime/internal/i18n"
	"goanime/internal/notify"
	"goanime/web/view"
)

var notifyOnFlags = flags.File{CurrentLevel: "L3", Flags: map[string]flags.Flag{
	"episode_notifications": {Level: "L3", Default: true},
}}

type followPages struct{ fakePages }

func (p followPages) Anime(ctx context.Context, slug string) (view.AnimePage, error) {
	a, err := p.fakePages.Anime(ctx, slug)
	if err == nil {
		a.ID = 1
	}
	return a, err
}

type fakeFollows struct {
	mu        sync.Mutex
	following map[int64]map[int64]bool
	optOut    map[int64]bool
	tokens    map[string]unsubTok
}

type unsubTok struct {
	viewer, anime int64
	title, slug   string
}

func (f *fakeFollows) ToggleFollow(_ context.Context, userID int64, slug string) (bool, error) {
	if slug != "lantern" {
		return false, notify.ErrNotFound
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.following[userID] == nil {
		f.following[userID] = map[int64]bool{}
	}
	on := !f.following[userID][1]
	if on {
		f.following[userID][1] = true
	} else {
		delete(f.following[userID], 1)
	}
	return on, nil
}

func (f *fakeFollows) Followed(_ context.Context, userID, animeID int64) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.following[userID][animeID], nil
}

func (f *fakeFollows) ListFollows(_ context.Context, userID int64, _ i18n.Lang) ([]view.AccountFollow, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if !f.following[userID][1] {
		return nil, nil
	}
	return []view.AccountFollow{{Slug: "lantern", Title: "Фонарь"}}, nil
}

func (f *fakeFollows) Prefs(_ context.Context, userID int64) (bool, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.optOut[userID], true, nil
}

func (f *fakeFollows) OptIn(_ context.Context, userID int64) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.optOut, userID)
	return nil
}

func (f *fakeFollows) Unsubscribe(_ context.Context, token string, unfollow bool) (bool, string, string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	u, ok := f.tokens[token]
	if !ok {
		return false, "", "", nil
	}
	f.optOut[u.viewer] = true
	if unfollow {
		if f.following[u.viewer] != nil {
			delete(f.following[u.viewer], u.anime)
		}
	}
	return true, u.title, u.slug, nil
}

func (f *fakeFollows) UnsubLookup(_ context.Context, token string, _ i18n.Lang) (bool, string, string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	u, ok := f.tokens[token]
	if !ok {
		return false, "", "", nil
	}
	return true, u.title, u.slug, nil
}

func notifyClient(t *testing.T, on bool) (*adminClient, *fakeViewers, *fakeFollows) {
	t.Helper()
	ff := &fakeFollows{following: map[int64]map[int64]bool{}, optOut: map[int64]bool{}, tokens: map[string]unsubTok{
		"good-token": {viewer: 0, anime: 1, title: "Фонарь", slug: "lantern"},
	}}
	c, fv := viewerClient(t, func(d *Deps) {
		d.Pages = followPages{}
		if on {
			d.Flags = notifyOnFlags
			d.Follows = ff
		}
	})
	return c, fv, ff
}

func TestFollowFlagOffNoRoutesOrUI(t *testing.T) {
	c, fv, ff := notifyClient(t, false)
	fv.add("a@example.com", "correct horse battery")
	c.viewerLogin("a@example.com", "correct horse battery", "")
	tok := csrfFrom(t, c.get("/account").Body.String())
	if r := c.post("/account/follows/lantern", url.Values{"_csrf": {tok}}, nil); r.Code != http.StatusNotFound {
		t.Fatalf("флаг выключен: POST follows → %d", r.Code)
	}
	if r := c.get("/account/notifications/unsubscribe?t=good-token"); r.Code != http.StatusNotFound {
		t.Fatalf("флаг выключен: GET unsub → %d", r.Code)
	}
	b := c.get("/anime/lantern").Body.String()
	for _, s := range []string{"Следить", "Following", "/account/follows/", "title-follow"} {
		if strings.Contains(b, s) {
			t.Errorf("флаг выключен: на странице %q", s)
		}
	}
	ab := c.get("/account").Body.String()
	if strings.Contains(ab, "Отслеживаемые тайтлы") {
		t.Fatal("список подписок при выключенном флаге")
	}
	if len(ff.following) != 0 {
		t.Fatal("подписка записана при выключенном флаге")
	}
}

func TestFollowHTTP(t *testing.T) {
	c, fv, ff := notifyClient(t, true)
	fv.add("a@example.com", "correct horse battery")

	g := c.get("/anime/lantern")
	gb := g.Body.String()
	if !strings.Contains(gb, "Войдите, чтобы следить") || !strings.Contains(gb, `/account/login?next=%2Fanime%2Flantern`) {
		t.Fatalf("гость без приглашения войти:\n%s", gb)
	}
	if strings.Contains(gb, `action="/account/follows/lantern"`) {
		t.Fatal("гостю форма подписки")
	}

	if r := c.post("/account/follows/lantern", url.Values{}, nil); r.Code != http.StatusForbidden {
		t.Fatalf("гость без CSRF: %d", r.Code)
	}

	c.viewerLogin("a@example.com", "correct horse battery", "")
	r := c.get("/anime/lantern")
	b := r.Body.String()
	if !strings.Contains(b, ">Следить<") || !strings.Contains(b, `action="/account/follows/lantern"`) {
		t.Fatalf("кнопка Следить:\n%s", b)
	}
	tok := csrfFrom(t, b)
	if r := c.post("/account/follows/lantern", url.Values{}, nil); r.Code != http.StatusForbidden {
		t.Fatalf("без CSRF: %d", r.Code)
	}
	pr := c.post("/account/follows/lantern", url.Values{"_csrf": {tok}}, nil)
	if pr.Code != http.StatusSeeOther || pr.Header().Get("Location") != "/anime/lantern?ok=followed" {
		t.Fatalf("подписка: %d %s", pr.Code, pr.Header().Get("Location"))
	}
	uid := fv.ids["a@example.com"]
	ff.mu.Lock()
	on := ff.following[uid][1]
	ff.mu.Unlock()
	if !on {
		t.Fatal("подписка не записана")
	}

	b2 := c.get("/anime/lantern?ok=followed").Body.String()
	if !strings.Contains(b2, ">Following<") || !strings.Contains(b2, "Вы следите за этим тайтлом") {
		t.Fatalf("кнопка Following:\n%s", b2)
	}
	tok2 := csrfFrom(t, b2)
	ur := c.post("/account/follows/lantern", url.Values{"_csrf": {tok2}}, nil)
	if ur.Code != http.StatusSeeOther || ur.Header().Get("Location") != "/anime/lantern?ok=unfollowed" {
		t.Fatalf("отписка: %d %s", ur.Code, ur.Header().Get("Location"))
	}

	// Неподтверждённый может подписаться и видит просьбу подтвердить.
	fv.unconf["a@example.com"] = true
	tok3 := csrfFrom(t, c.get("/anime/lantern").Body.String())
	if r := c.post("/account/follows/lantern", url.Values{"_csrf": {tok3}}, nil); r.Code != http.StatusSeeOther {
		t.Fatalf("неподтверждённый: %d", r.Code)
	}
	b3 := c.get("/anime/lantern").Body.String()
	if !strings.Contains(b3, "подтвердите адрес") || !strings.Contains(b3, "/account/confirm/resend") {
		t.Fatalf("нет просьбы подтвердить:\n%s", b3)
	}

	ab := c.get("/account").Body.String()
	if !strings.Contains(ab, "Отслеживаемые тайтлы") || !strings.Contains(ab, "/anime/lantern") {
		t.Fatalf("список в аккаунте:\n%s", ab)
	}

	// Неизвестный тайтл — 404.
	if r := c.post("/account/follows/no-such", url.Values{"_csrf": {csrfFrom(t, c.get("/account").Body.String())}}, nil); r.Code != http.StatusNotFound {
		t.Fatalf("неизвестный slug: %d", r.Code)
	}
}

func TestUnsubscribeHTTP(t *testing.T) {
	c, fv, ff := notifyClient(t, true)
	fv.add("a@example.com", "correct horse battery")
	c.viewerLogin("a@example.com", "correct horse battery", "")
	uid := fv.ids["a@example.com"]
	ff.mu.Lock()
	ff.tokens["good-token"] = unsubTok{viewer: uid, anime: 1, title: "Фонарь", slug: "lantern"}
	ff.following[uid] = map[int64]bool{1: true}
	ff.mu.Unlock()

	// Без входа и без age cookie путь всё равно открыт (age-exempt): снимем cookie возраста, если есть.
	g := c.get("/account/notifications/unsubscribe?t=bad")
	if g.Code != http.StatusNotFound || !strings.Contains(g.Body.String(), "недействительна") {
		t.Fatalf("плохой токен: %d %s", g.Code, g.Body.String())
	}
	ok := c.get("/account/notifications/unsubscribe?t=good-token")
	if ok.Code != http.StatusOK || !strings.Contains(ok.Body.String(), "Отключить письма") {
		t.Fatalf("форма отписки: %d %s", ok.Code, ok.Body.String())
	}
	// One-click POST без CSRF.
	pr := c.post("/account/notifications/unsubscribe?t=good-token", url.Values{"List-Unsubscribe": {"One-Click"}}, nil)
	if pr.Code != http.StatusOK || !strings.Contains(pr.Body.String(), "отключены") {
		t.Fatalf("one-click: %d %s", pr.Code, pr.Body.String())
	}
	ff.mu.Lock()
	opted := ff.optOut[uid]
	ff.mu.Unlock()
	if !opted {
		t.Fatal("отказ не записан")
	}
}
