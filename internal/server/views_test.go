package server

import (
	"context"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"goanime/internal/flags"
	"goanime/internal/trending"
	"goanime/web/view"
)

type viewCall struct {
	episode int64
	country string
	hash    []byte
}

type fakeViews struct {
	mu       sync.Mutex
	calls    []viewCall
	playable bool
	err      error
}

func (f *fakeViews) Record(_ context.Context, episodeID int64, country string, viewerHash []byte) (bool, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, viewCall{episode: episodeID, country: country, hash: append([]byte(nil), viewerHash...)})
	if f.err != nil {
		return false, false, f.err
	}
	return f.playable, f.playable, nil
}

func trendingFlags() flags.File {
	return flags.File{CurrentLevel: "L1", Flags: map[string]flags.Flag{
		"trending_auto": {Level: "L4", Default: true, Exception: "docs/adr/0041-trending-auto-flag-exception.md", ExceptionUntil: "2027-02-11"},
	}}
}

func viewKey() []byte { return bytesRepeat(0x3c, 32) }

func bytesRepeat(b byte, n int) []byte {
	s := make([]byte, n)
	for i := range s {
		s[i] = b
	}
	return s
}

var viewHdr = map[string]string{
	"Origin": "http://example.com", "Sec-Fetch-Site": "same-origin", viewHeader: "1", "User-Agent": "hp-test",
}

func viewClient(t *testing.T, rec *fakeViews) (*adminClient, *fakeViewers) {
	t.Helper()
	key := viewKey()
	return viewerClient(t, func(d *Deps) {
		d.Flags = trendingFlags()
		d.ViewKey = key
		d.Views = rec
	})
}

func TestViewBeaconGuards(t *testing.T) {
	rec := &fakeViews{playable: true}
	c, fv := viewClient(t, rec)
	fv.add("a@example.com", "correct horse battery")
	if r := c.post("/views/1", nil, viewHdr); r.Code != http.StatusNoContent {
		t.Fatalf("гость: %d", r.Code)
	}
	if len(rec.calls) != 0 {
		t.Fatal("гость записан")
	}
	c.viewerLogin("a@example.com", "correct horse battery", "")
	for name, h := range map[string]map[string]string{
		"без заголовка": {"Origin": "http://example.com", "User-Agent": "hp-test"},
		"без Origin":    {viewHeader: "1", "User-Agent": "hp-test"},
		"чужой Origin":  {"Origin": "https://evil.example", viewHeader: "1", "User-Agent": "hp-test"},
		"cross-site":    {"Origin": "http://example.com", "Sec-Fetch-Site": "cross-site", viewHeader: "1", "User-Agent": "hp-test"},
	} {
		if r := c.post("/views/1", nil, h); r.Code != http.StatusForbidden {
			t.Errorf("%s: %d", name, r.Code)
		}
	}
	if r := c.post("/views/01", nil, viewHdr); r.Code != http.StatusNotFound {
		t.Errorf("ведущий ноль: %d", r.Code)
	}
	if r := c.post("/views/0", nil, viewHdr); r.Code != http.StatusNotFound {
		t.Errorf("нулевой id: %d", r.Code)
	}
	if len(rec.calls) != 0 {
		t.Fatal("запись в обход проверок")
	}
	if r := c.post("/views/1", nil, viewHdr); r.Code != http.StatusNoContent {
		t.Fatalf("успех: %d", r.Code)
	}
	if len(rec.calls) != 1 || rec.calls[0].episode != 1 || len(rec.calls[0].hash) != 32 {
		t.Fatalf("вызов: %+v", rec.calls)
	}
}

func TestViewBeaconUnplayableAndStaffAndUnconfirmed(t *testing.T) {
	rec := &fakeViews{playable: false}
	c, fv := viewClient(t, rec)
	fv.add("a@example.com", "correct horse battery")
	c.viewerLogin("a@example.com", "correct horse battery", "")
	if r := c.post("/views/1", nil, viewHdr); r.Code != http.StatusNotFound {
		t.Fatalf("нельзя смотреть: %d", r.Code)
	}
	if len(rec.calls) != 1 {
		t.Fatalf("должен спросить recorder: %d", len(rec.calls))
	}

	rec2 := &fakeViews{playable: true}
	c2, fv2 := viewClient(t, rec2)
	fv2.unconf["b@example.com"] = true
	fv2.add("b@example.com", "correct horse battery")
	c2.viewerLogin("b@example.com", "correct horse battery", "")
	if r := c2.post("/views/1", nil, viewHdr); r.Code != http.StatusNoContent || len(rec2.calls) != 0 {
		t.Fatalf("неподтверждённый: %d calls=%d", r.Code, len(rec2.calls))
	}

	rec3 := &fakeViews{playable: true}
	c3, fv3 := viewClient(t, rec3)
	fv3.add("c@example.com", "correct horse battery")
	c3.viewerLogin("c@example.com", "correct horse battery", "")
	login(t, c3) // сессия персонала с MFA
	if r := c3.post("/views/1", nil, viewHdr); r.Code != http.StatusNoContent || len(rec3.calls) != 0 {
		t.Fatalf("персонал: %d calls=%d", r.Code, len(rec3.calls))
	}
}

func TestViewBeaconFlagOffAndNoKey(t *testing.T) {
	c, fv := viewerClient(t, nil) // флаг выключен
	fv.add("a@example.com", "correct horse battery")
	c.viewerLogin("a@example.com", "correct horse battery", "")
	if r := c.post("/views/1", nil, viewHdr); r.Code != http.StatusNotFound {
		t.Fatalf("флаг выключен: %d", r.Code)
	}
	rec := &fakeViews{playable: true}
	c2, fv2 := viewerClient(t, func(d *Deps) {
		d.Flags = trendingFlags()
		d.Views = rec
		// без ViewKey
	})
	fv2.add("a@example.com", "correct horse battery")
	c2.viewerLogin("a@example.com", "correct horse battery", "")
	if r := c2.post("/views/1", nil, viewHdr); r.Code != http.StatusNoContent || len(rec.calls) != 0 {
		t.Fatalf("без ключа: %d calls=%d", r.Code, len(rec.calls))
	}
}

func TestViewBeaconEmptyUA(t *testing.T) {
	rec := &fakeViews{playable: true}
	c, fv := viewClient(t, rec)
	fv.add("a@example.com", "correct horse battery")
	c.viewerLogin("a@example.com", "correct horse battery", "")
	h := map[string]string{"Origin": "http://example.com", "Sec-Fetch-Site": "same-origin", viewHeader: "1", "User-Agent": ""}
	if r := c.post("/views/1", nil, h); r.Code != http.StatusNoContent || len(rec.calls) != 0 {
		t.Fatalf("пустой UA: %d calls=%d", r.Code, len(rec.calls))
	}
}

func TestHomeTrendingBlockAndCache(t *testing.T) {
	d := deps()
	d.Flags = trendingFlags()
	d.Home = fakeHome{h: view.Home{Featured: []view.Card{{Slug: "orbit", Title: "Орбита", Badge: "ТОП-1"}}, FeaturedAuto: true}}
	rec := get(t, d, "/")
	b := rec.Body.String()
	if rec.Code != 200 || !strings.Contains(b, "В тренде") || !strings.Contains(b, "Самые просматриваемые за последние 7 дней.") || strings.Contains(b, "Подборка") {
		t.Fatalf("автоблок: %d %s", rec.Code, b[:min(800, len(b))])
	}
	if rec.Header().Get("Cache-Control") != "private, max-age=60" {
		t.Fatalf("кэш гостя: %q", rec.Header().Get("Cache-Control"))
	}
	d.Home = fakeHome{h: view.Home{Featured: []view.Card{{Slug: "orbit", Title: "Орбита"}}, FeaturedAuto: true, FeaturedFallback: true}}
	rec = get(t, d, "/")
	if !strings.Contains(rec.Body.String(), "Пока мало просмотров") {
		t.Fatalf("запасной подзаголовок: %s", rec.Body.String()[:min(600, rec.Body.Len())])
	}
	d.Home = fakeHome{h: view.Home{FeaturedAuto: true}}
	rec = get(t, d, "/")
	if strings.Contains(rec.Body.String(), "В тренде") {
		t.Fatal("пустой блок должен быть скрыт")
	}
}

func TestFeaturedRetiredWhenTrendingAuto(t *testing.T) {
	c, fa := newAdminClientWith(t, true, func(d *Deps) {
		d.Flags = trendingFlags()
	})
	fa.hasTOTP = true
	login(t, c)
	tok := csrfFrom(t, c.get("/admin").Body.String())
	form := url.Values{"_csrf": {tok}, "slug": {"test-anime"}, "title": {"Тест"}, "kind": {"tv"}, "year": {"2020"}, "age_rating": {"18+"}, "release_status": {"completed"}}
	if r := c.post("/admin/anime", form, nil); r.Code != http.StatusSeeOther {
		t.Fatalf("создание: %d", r.Code)
	}
	g := c.get("/admin/anime/1")
	body := g.Body.String()
	if g.Code != 200 || !strings.Contains(body, "автоматическим блоком «В тренде»") || strings.Contains(body, "Сохранить позицию") {
		t.Fatalf("форма: %d %s", g.Code, body[:min(1200, len(body))])
	}
	tok = csrfFrom(t, body)
	if r := c.post("/admin/anime/1/featured", url.Values{"_csrf": {tok}, "rank": {"3"}}, nil); r.Code != http.StatusNotFound {
		t.Fatalf("POST featured: %d", r.Code)
	}
	if c.cat.anime[1].FeaturedRank.Valid && int(c.cat.anime[1].FeaturedRank.Int16) == 3 {
		t.Fatal("позиция изменилась при включённом флаге")
	}
}

func TestPlayerJSViewBeacon(t *testing.T) {
	b, err := os.ReadFile(filepath.Join("..", "..", "web", "static", "player.js"))
	if err != nil {
		t.Fatal(err)
	}
	s := string(b)
	for _, w := range []string{"data-view", "X-HP-View", "playing", "/views/"} {
		if !strings.Contains(s, w) {
			t.Errorf("player.js: нет %q", w)
		}
	}
	if !strings.Contains(s, "addEventListener('playing'") && !strings.Contains(s, `addEventListener("playing"`) {
		t.Error("маяк должен слушаться на playing, не на загрузке страницы")
	}
}

func TestViewHashStableForViewer(t *testing.T) {
	key := viewKey()
	a := trending.Hash(key, trending.TodayUTC(), 7)
	b := trending.Hash(key, trending.TodayUTC(), 7)
	if len(a) != 32 || string(a) != string(b) {
		t.Fatal("хеш нестабилен")
	}
}
