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
	"goanime/web/view"
)

var inAppNotifyFlags = flags.File{CurrentLevel: "L4", Flags: map[string]flags.Flag{
	"auth_ui":               {Level: "L3", Default: true},
	"episode_notifications": {Level: "L3", Default: true},
	"in_app_notifications":  {Level: "L4", Default: true},
}}

type fakeNotifications struct {
	mu     sync.Mutex
	items  map[int64][]view.NotificationItem
	unread map[int64]int
}

func newFakeNotifications() *fakeNotifications {
	return &fakeNotifications{
		items:  map[int64][]view.NotificationItem{},
		unread: map[int64]int{},
	}
}

func (f *fakeNotifications) UnreadCount(_ context.Context, userID int64) (int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if n, ok := f.unread[userID]; ok {
		return n, nil
	}
	var c int
	for _, it := range f.items[userID] {
		if !it.Read {
			c++
		}
	}
	return c, nil
}

func (f *fakeNotifications) ListNotifications(_ context.Context, userID int64, page, perPage int, _ i18n.Lang) ([]view.NotificationItem, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	all := f.items[userID]
	start := (page - 1) * perPage
	if start >= len(all) {
		return nil, false, nil
	}
	end := start + perPage
	hasMore := end < len(all)
	if end > len(all) {
		end = len(all)
	}
	out := make([]view.NotificationItem, end-start)
	copy(out, all[start:end])
	return out, hasMore, nil
}

func (f *fakeNotifications) MarkRead(_ context.Context, userID, id int64) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.unread, userID)
	for i := range f.items[userID] {
		if f.items[userID][i].ID == id {
			f.items[userID][i].Read = true
		}
	}
	return nil
}

func (f *fakeNotifications) MarkAllRead(_ context.Context, userID int64) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.unread, userID)
	for i := range f.items[userID] {
		f.items[userID][i].Read = true
	}
	return nil
}

func inAppClient(t *testing.T, on bool) (*adminClient, *fakeViewers, *fakeNotifications) {
	t.Helper()
	fn := newFakeNotifications()
	ff := &fakeFollows{following: map[int64]map[int64]bool{}, optOut: map[int64]bool{}, tokens: map[string]unsubTok{
		"good-unsub": {viewer: 1, anime: 1, title: "Фонарь", slug: "lantern"},
	}}
	c, fv := viewerClient(t, func(d *Deps) {
		d.Follows = ff
		d.Notifications = fn
		if on {
			d.Flags = inAppNotifyFlags
		} else {
			d.Flags = flags.File{CurrentLevel: "L3", Flags: map[string]flags.Flag{
				"auth_ui":               {Level: "L3", Default: true},
				"episode_notifications": {Level: "L3", Default: true},
				"in_app_notifications":  {Level: "L4", Default: false},
			}}
		}
	})
	return c, fv, fn
}

func TestInAppNotificationsFlagOff(t *testing.T) {
	c, fv, fn := inAppClient(t, false)
	fv.add("off@example.com", "correct horse battery")
	c.viewerLogin("off@example.com", "correct horse battery", "")
	fn.unread[1] = 3

	// Шапка без колокольчика.
	if r := c.get("/"); r.Code != http.StatusOK || strings.Contains(r.Body.String(), "notif-bell") {
		t.Fatalf("колокольчик не должен показываться при выключенном флаге: %d", r.Code)
	}
	// Все три маршрута — 404.
	if r := c.get("/account/notifications"); r.Code != http.StatusNotFound {
		t.Fatalf("GET /account/notifications: %d, ждали 404", r.Code)
	}
	if r := c.post("/account/notifications/1/read", nil, nil); r.Code != http.StatusNotFound {
		t.Fatalf("POST read: %d, ждали 404", r.Code)
	}
	if r := c.post("/account/notifications/read-all", nil, nil); r.Code != http.StatusNotFound {
		t.Fatalf("POST read-all: %d, ждали 404", r.Code)
	}
	// Маршрут отписки от писем по-прежнему работает.
	if r := c.get("/account/notifications/unsubscribe?t=good-unsub"); r.Code != http.StatusOK {
		t.Fatalf("unsubscribe должен остаться рабочим: %d", r.Code)
	}
}

func TestInAppNotificationsBellListAndRead(t *testing.T) {
	c, fv, fn := inAppClient(t, true)
	fv.add("bell@example.com", "correct horse battery")

	// Гость: колокольчика нет, /account/notifications ведёт на вход.
	if r := c.get("/"); r.Code != http.StatusOK || strings.Contains(r.Body.String(), "notif-bell") {
		t.Fatalf("гость не должен видеть колокольчик: %d", r.Code)
	}
	if r := c.get("/account/notifications"); r.Code != http.StatusSeeOther || !strings.Contains(r.Header().Get("Location"), "/account/login") {
		t.Fatalf("гость на /account/notifications: %d %s", r.Code, r.Header().Get("Location"))
	}

	c.viewerLogin("bell@example.com", "correct horse battery", "")
	uid := fv.ids["bell@example.com"]
	fn.items[uid] = []view.NotificationItem{
		{ID: 10, Kind: "episode_published", AnimeSlug: "lantern", AnimeTitle: "Фонарь", EpisodeNumber: 2, URL: "/anime/lantern/episodes/2", Read: false},
		{ID: 11, Kind: "episode_published", AnimeSlug: "lantern", AnimeTitle: "Фонарь", EpisodeNumber: 1, URL: "/anime/lantern/episodes/1", Read: false},
	}

	// Вошедший зритель: колокольчик и бейдж «2» в шапке.
	if r := c.get("/"); r.Code != http.StatusOK || !strings.Contains(r.Body.String(), "notif-bell") || !strings.Contains(r.Body.String(), ">2<") {
		t.Fatalf("ожидали колокольчик с бейджем 2: %d", r.Code)
	}

	// Бейдж > 99 обрезается до 99+.
	fn.unread[uid] = 150
	if r := c.get("/"); r.Code != http.StatusOK || !strings.Contains(r.Body.String(), ">99+<") {
		t.Fatalf("ожидали бейдж 99+: %d", r.Code)
	}
	delete(fn.unread, uid)

	// GET /account/notifications: 200, no-store, оба элемента, берём CSRF.
	r := c.get("/account/notifications")
	if r.Code != http.StatusOK || !strings.Contains(r.Header().Get("Cache-Control"), "no-store") {
		t.Fatalf("GET /account/notifications: %d %q", r.Code, r.Header().Get("Cache-Control"))
	}
	body := r.Body.String()
	if !strings.Contains(body, "/anime/lantern/episodes/2") || !strings.Contains(body, "notif-item--unread") {
		t.Fatalf("нет ссылки или подсветки непрочитанного")
	}
	tok := csrfFrom(t, body)

	// Неверный page → 400.
	if r := c.get("/account/notifications?page=abc"); r.Code != http.StatusBadRequest {
		t.Fatalf("page=abc: %d, ждали 400", r.Code)
	}

	// POST без CSRF → 403.
	if r := c.post("/account/notifications/10/read", nil, nil); r.Code != http.StatusForbidden {
		t.Fatalf("POST read без CSRF: %d, ждали 403", r.Code)
	}
	if r := c.post("/account/notifications/read-all", nil, nil); r.Code != http.StatusForbidden {
		t.Fatalf("POST read-all без CSRF: %d, ждали 403", r.Code)
	}

	// Неверный id → 404.
	if r := c.post("/account/notifications/bad/read", url.Values{"_csrf": {tok}}, nil); r.Code != http.StatusNotFound {
		t.Fatalf("неверный id: %d, ждали 404", r.Code)
	}

	// Корректный POST mark-one-read → 303, счётчик падает до 1.
	if r := c.post("/account/notifications/10/read", url.Values{"_csrf": {tok}}, nil); r.Code != http.StatusSeeOther || r.Header().Get("Location") != "/account/notifications?ok=read" {
		t.Fatalf("mark-one-read: %d %s", r.Code, r.Header().Get("Location"))
	}
	if cnt, _ := fn.UnreadCount(context.Background(), uid); cnt != 1 {
		t.Fatalf("после mark-one-read unread=%d, ждали 1", cnt)
	}

	// Корректный POST read-all → 303, счётчик падает до 0.
	if r := c.post("/account/notifications/read-all", url.Values{"_csrf": {tok}}, nil); r.Code != http.StatusSeeOther || r.Header().Get("Location") != "/account/notifications?ok=read_all" {
		t.Fatalf("read-all: %d %s", r.Code, r.Header().Get("Location"))
	}
	if cnt, _ := fn.UnreadCount(context.Background(), uid); cnt != 0 {
		t.Fatalf("после read-all unread=%d, ждали 0", cnt)
	}

	// Маршрут отписки от писем не затронут.
	if r := c.get("/account/notifications/unsubscribe?t=good-unsub"); r.Code != http.StatusOK {
		t.Fatalf("unsubscribe: %d", r.Code)
	}
}

// TestInAppNotificationsRepliesAndModerationKinds — ADR 0096: новые виды уведомлений выводятся
// со своей подписью и ссылкой; без ссылки подпись показывается текстом.
func TestInAppNotificationsRepliesAndModerationKinds(t *testing.T) {
	c, fv, fn := inAppClient(t, true)
	fv.add("kinds@example.com", "correct horse battery")
	c.viewerLogin("kinds@example.com", "correct horse battery", "")
	uid := fv.ids["kinds@example.com"]
	fn.items[uid] = []view.NotificationItem{
		{ID: 20, Kind: "episode_comment_reply", Text: "Ответ на ваш комментарий: Фонарь, серия 2", URL: "/anime/lantern/episodes/2#c77"},
		{ID: 21, Kind: "article_comment_reply", Text: "Ответ на ваш комментарий к статье «Новости»", URL: "/articles/news#c5"},
		{ID: 22, Kind: "article_comment_reply", Text: "Ответ на ваш комментарий к статье «Архив»"},
		{ID: 23, Kind: "moderation_sanction", Text: "Модерация: для вашего аккаунта вынесено ограничение", URL: "/account"},
		{ID: 24, Kind: "moderation_appeal_approved", Text: "Модерация: ваша апелляция удовлетворена", URL: "/account"},
	}
	r := c.get("/account/notifications")
	if r.Code != http.StatusOK {
		t.Fatalf("GET: %d", r.Code)
	}
	body := r.Body.String()
	for _, want := range []string{
		`href="/anime/lantern/episodes/2#c77">Ответ на ваш комментарий: Фонарь, серия 2<`,
		`href="/articles/news#c5">Ответ на ваш комментарий к статье «Новости»<`,
		`<span class="notif-item-link">Ответ на ваш комментарий к статье «Архив»</span>`,
		`href="/account">Модерация: для вашего аккаунта вынесено ограничение<`,
		`href="/account">Модерация: ваша апелляция удовлетворена<`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("нет %s", want)
		}
	}
}
