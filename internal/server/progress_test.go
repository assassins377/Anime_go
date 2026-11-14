package server

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"goanime/internal/flags"
	"goanime/internal/viewer"
)

// Fake прогресса (ADR 0017): по зрителю и серии; смотреть можно только серию 1 (как fakePlayback).
func (f *fakeViewers) uid(tok string) (int64, bool) {
	e, ok := f.sessions[tok]
	if !ok || f.disabled[e] {
		return 0, false
	}
	return f.ids[e], true
}

func (f *fakeViewers) SaveProgress(_ context.Context, tok string, ep int64, pos, dur int, _ string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if pos < 0 || dur < 0 || pos > viewer.MaxMediaSec || dur > viewer.MaxMediaSec {
		return viewer.ErrProgress
	}
	u, ok := f.uid(tok)
	if !ok {
		return viewer.ErrNoSession
	}
	if e := f.sessions[tok]; f.forget[e] {
		return nil
	}
	if ep != 1 {
		return viewer.ErrNotFound
	}
	if f.progress == nil {
		f.progress = map[int64]map[int64][2]int{}
	}
	if f.progress[u] == nil {
		f.progress[u] = map[int64][2]int{}
	}
	f.progress[u][ep] = [2]int{pos, dur}
	if f.updated == nil {
		f.updated = map[int64]map[int64]time.Time{}
	}
	if f.updated[u] == nil {
		f.updated[u] = map[int64]time.Time{}
	}
	f.updated[u][ep] = time.Now()
	if f.hidden != nil {
		delete(f.hidden[u], ep)
	}
	return nil
}

func (f *fakeViewers) Progress(_ context.Context, tok string, ep int64) (int, int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	u, ok := f.uid(tok)
	if !ok {
		return 0, 0, viewer.ErrNoSession
	}
	p := f.progress[u][ep]
	return p[0], p[1], nil
}

func (f *fakeViewers) History(_ context.Context, tok string) ([]viewer.HistoryItem, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	u, ok := f.uid(tok)
	if !ok {
		return nil, viewer.ErrNoSession
	}
	var out []viewer.HistoryItem
	for ep, p := range f.progress[u] {
		out = append(out, viewer.HistoryItem{EpisodeID: ep, AnimeSlug: "lantern", AnimeTitle: "Фонарь <b>", Number: int(ep), Position: p[0], Duration: p[1], Updated: time.Unix(0, 0)})
	}
	return out, nil
}

func (f *fakeViewers) ClearHistory(_ context.Context, tok string) (int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	u, ok := f.uid(tok)
	if !ok {
		return 0, viewer.ErrNoSession
	}
	n := int64(len(f.progress[u]))
	delete(f.progress, u)
	return n, nil
}

func (f *fakeViewers) HideProgress(_ context.Context, tok string, ep int64) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	u, ok := f.uid(tok)
	if !ok {
		return viewer.ErrNoSession
	}
	if f.progress[u] == nil {
		return nil
	}
	if _, ok := f.progress[u][ep]; !ok {
		return nil
	}
	if f.hidden == nil {
		f.hidden = map[int64]map[int64]bool{}
	}
	if f.hidden[u] == nil {
		f.hidden[u] = map[int64]bool{}
	}
	f.hidden[u][ep] = true
	return nil
}

func (f *fakeViewers) ContinueWatching(_ context.Context, tok, _ string) ([]viewer.ContinueItem, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	u, ok := f.uid(tok)
	if !ok {
		return nil, viewer.ErrNoSession
	}
	var out []viewer.ContinueItem
	for ep, p := range f.progress[u] {
		if ep != 1 || viewer.ResumeAt(p[0], p[1]) == 0 || f.hidden[u][ep] {
			continue
		}
		out = append(out, viewer.ContinueItem{EpisodeID: ep, AnimeID: 1, AnimeSlug: "lantern", AnimeTitle: "Фонарь <b>", Number: int(ep), Position: p[0], Duration: p[1]})
	}
	return out, nil
}

func (f *fakeViewers) TitleContinue(_ context.Context, tok, slug, _ string) (viewer.TitleContinue, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	u, ok := f.uid(tok)
	if !ok {
		return viewer.TitleContinue{}, viewer.ErrNoSession
	}
	if slug != "lantern" {
		return viewer.TitleContinue{}, nil
	}
	var rows []viewer.EpisodeProgress
	for _, n := range []int64{1, 2} {
		p, has := f.progress[u][n]
		row := viewer.EpisodeProgress{EpisodeID: n, Number: int(n), Has: has}
		if has {
			row.Position, row.Duration = p[0], p[1]
			if f.updated != nil {
				row.Updated = f.updated[u][n]
			}
		}
		rows = append(rows, row)
	}
	return viewer.PickTitleContinue(rows), nil
}

func (f *fakeViewers) ClearHistoryForAnime(_ context.Context, tok, slug string) (int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	u, ok := f.uid(tok)
	if !ok {
		return 0, viewer.ErrNoSession
	}
	if slug != "lantern" || f.progress[u] == nil {
		return 0, nil
	}
	var n int64
	for _, ep := range []int64{1, 2} {
		if _, ok := f.progress[u][ep]; ok {
			delete(f.progress[u], ep)
			n++
		}
	}
	return n, nil
}

var progressHdr = map[string]string{"Origin": "http://example.com", "Sec-Fetch-Site": "same-origin", progressHeader: "1"}

func TestWatchProgressSaveGuards(t *testing.T) {
	c, fv := viewerClient(t, nil)
	fv.add("a@example.com", "correct horse battery")
	form := url.Values{"pos": {"120"}, "dur": {"1440"}}
	if r := c.post("/account/progress/1", form, progressHdr); r.Code != http.StatusForbidden {
		t.Fatalf("гость: %d", r.Code)
	}
	c.viewerLogin("a@example.com", "correct horse battery", "")
	// Без заголовка и без form Content-Type — по-прежнему 403 (не sendBeacon).
	plain := httptest.NewRequest(http.MethodPost, "/account/progress/1", strings.NewReader("pos=120&dur=1440"))
	plain.Header.Set("Content-Type", "text/plain")
	plain.Header.Set("Origin", "http://example.com")
	if r := c.do(plain); r.Code != http.StatusForbidden {
		t.Errorf("без заголовка и не form: %d", r.Code)
	}
	for name, h := range map[string]map[string]string{
		"без Origin":     {progressHeader: "1"},
		"чужой Origin":   {"Origin": "https://evil.example", progressHeader: "1"},
		"cross-site":     {"Origin": "http://example.com", "Sec-Fetch-Site": "cross-site", progressHeader: "1"},
		"same-site":      {"Origin": "http://example.com", "Sec-Fetch-Site": "same-site", progressHeader: "1"},
		"Origin null":    {"Origin": "null", progressHeader: "1"},
		"заголовок не 1": {"Origin": "http://example.com", progressHeader: "yes"},
	} {
		if r := c.post("/account/progress/1", form, h); r.Code != http.StatusForbidden {
			t.Errorf("%s: %d", name, r.Code)
		}
	}
	if len(fv.progress) != 0 {
		t.Fatal("сохранено в обход проверок")
	}
	// Неподтверждённый зритель (видео ему закрыто) прогресс не сохраняет.
	fv.unconf["a@example.com"] = true
	if r := c.post("/account/progress/1", form, progressHdr); r.Code != http.StatusForbidden {
		t.Errorf("неподтверждённый: %d", r.Code)
	}
	delete(fv.unconf, "a@example.com")
	if len(fv.progress) != 0 {
		t.Fatal("сохранено неподтверждённым")
	}
	for _, bad := range []url.Values{{"pos": {"-1"}, "dur": {"10"}}, {"pos": {"x"}, "dur": {"10"}}, {"pos": {"10"}}, {"pos": {"99999999"}, "dur": {"1"}}} {
		if r := c.post("/account/progress/1", bad, progressHdr); r.Code != http.StatusBadRequest {
			t.Errorf("%v: %d", bad, r.Code)
		}
	}
	for _, p := range []string{"/account/progress/2", "/account/progress/01", "/account/progress/0", "/account/progress/abc"} {
		if r := c.post(p, form, progressHdr); r.Code != http.StatusNotFound {
			t.Errorf("%s: %d", p, r.Code)
		}
	}
	r := c.post("/account/progress/1", form, progressHdr)
	if r.Code != http.StatusNoContent || r.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("сохранение: %d %q", r.Code, r.Header().Get("Cache-Control"))
	}
	if fv.progress[fv.ids["a@example.com"]][1] != [2]int{120, 1440} {
		t.Fatalf("%v", fv.progress)
	}
	// sendBeacon: тот же Origin и form-urlencoded, без X-HP-Progress.
	beacon := map[string]string{"Origin": "http://example.com", "Sec-Fetch-Site": "same-origin"}
	if r := c.post("/account/progress/1", url.Values{"pos": {"200"}, "dur": {"1440"}}, beacon); r.Code != http.StatusNoContent {
		t.Fatalf("sendBeacon: %d", r.Code)
	}
	if fv.progress[fv.ids["a@example.com"]][1] != [2]int{200, 1440} {
		t.Fatalf("после sendBeacon: %v", fv.progress)
	}
}

func TestWatchProgressResumeAndHistory(t *testing.T) {
	c, fv := viewerClient(t, nil)
	fv.add("a@example.com", "correct horse battery")
	fv.add("b@example.com", "correct horse battery")
	c.viewerLogin("a@example.com", "correct horse battery", "")
	b := c.get("/anime/lantern/episodes/1").Body.String()
	if !strings.Contains(b, `data-save="/account/progress/1"`) || !strings.Contains(b, `data-resume="0"`) || strings.Contains(b, "data-restart") {
		t.Fatalf("без прогресса:\n%s", b)
	}
	if r := c.post("/account/progress/1", url.Values{"pos": {"754"}, "dur": {"1440"}}, progressHdr); r.Code != http.StatusNoContent {
		t.Fatal(r.Code)
	}
	r := c.get("/anime/lantern/episodes/1")
	if b := r.Body.String(); !strings.Contains(b, `data-resume="754"`) || !strings.Contains(b, "data-restart") || r.Header().Get("Cache-Control") != "private, no-store" {
		t.Fatalf("продолжение:\n%s", b)
	}
	h := c.get("/account/history")
	hb := h.Body.String()
	if h.Code != 200 || h.Header().Get("Cache-Control") != "no-store" || !strings.Contains(hb, "12:34 · 52%") ||
		!strings.Contains(hb, `href="/anime/lantern/episodes/1"`) || strings.Contains(hb, "<b>") || !strings.Contains(hb, "noindex") {
		t.Fatalf("история: %d\n%s", h.Code, hb)
	}
	if !strings.Contains(c.get("/account").Body.String(), `href="/account/history"`) {
		t.Error("нет ссылки на историю")
	}

	// Зритель B: своя пустая история, чужой прогресс не виден и не переписывается.
	tb := fv.loginOther("b@example.com")
	ca := c.cookies[viewerCookieSecure]
	c.cookies[viewerCookieSecure] = &http.Cookie{Name: viewerCookieSecure, Value: tb}
	if b := c.get("/account/history").Body.String(); strings.Contains(b, "/anime/lantern/episodes/1") {
		t.Fatal("B видит историю A")
	}
	if b := c.get("/anime/lantern/episodes/1").Body.String(); !strings.Contains(b, `data-resume="0"`) {
		t.Fatal("B получил позицию A")
	}
	_ = c.post("/account/progress/1", url.Values{"pos": {"30"}, "dur": {"1440"}}, progressHdr)
	csrfB := csrfFrom(t, c.get("/account/history").Body.String())
	_ = c.post("/account/history/clear", url.Values{"_csrf": {csrfB}}, nil)
	if fv.progress[fv.ids["a@example.com"]][1] != [2]int{754, 1440} {
		t.Fatalf("B изменил прогресс A: %v", fv.progress)
	}
	c.cookies[viewerCookieSecure] = ca

	// Очистка: без CSRF — 403, с CSRF — пусто.
	if r := c.post("/account/history/clear", url.Values{}, nil); r.Code != http.StatusForbidden {
		t.Fatalf("очистка без CSRF: %d", r.Code)
	}
	csrf := csrfFrom(t, c.get("/account/history").Body.String())
	if r := c.post("/account/history/clear", url.Values{"_csrf": {csrf}}, nil); r.Code != http.StatusSeeOther || r.Header().Get("Location") != "/account/history?ok=cleared" {
		t.Fatalf("очистка: %d %s", r.Code, r.Header().Get("Location"))
	}
	if b := c.get("/account/history?ok=cleared").Body.String(); !strings.Contains(b, "История очищена.") || !strings.Contains(b, "История пуста.") {
		t.Fatal("после очистки")
	}
	// Гость — на вход.
	delete(c.cookies, viewerCookieSecure)
	if r := c.get("/account/history"); r.Code != http.StatusSeeOther || !strings.HasPrefix(r.Header().Get("Location"), "/account/login") {
		t.Fatalf("гость: %d", r.Code)
	}
}

func TestResumeAtAndClock(t *testing.T) {
	for _, tc := range [][3]int{{0, 100, 0}, {9, 100, 0}, {10, 100, 10}, {70, 100, 70}, {71, 100, 0}, {500, 0, 500}} {
		if got := viewer.ResumeAt(tc[0], tc[1]); got != tc[2] {
			t.Errorf("ResumeAt(%d,%d)=%d", tc[0], tc[1], got)
		}
	}
	if viewer.Percent(754, 1440) != 52 || viewer.Percent(5, 0) != 0 || viewer.Percent(2000, 1000) != 100 {
		t.Error("Percent")
	}
}

func TestContinueWatchingHomeCacheAndIsolation(t *testing.T) {
	c, fv := viewerClient(t, nil)
	fv.add("a@example.com", "correct horse battery")
	fv.add("b@example.com", "correct horse battery")

	guest := c.get("/")
	gb := guest.Body.String()
	if guest.Code != 200 {
		t.Fatalf("гость: %d", guest.Code)
	}
	if strings.Contains(gb, "Продолжить просмотр") || strings.Contains(gb, "Фонарь") || strings.Contains(gb, `id="continue"`) {
		t.Fatalf("гость увидел блок:\n%s", gb)
	}
	if guest.Header().Get("Cache-Control") != "public, max-age=60" || !strings.Contains(guest.Header().Get("Vary"), "Cookie") {
		t.Fatalf("кэш гостя: %q vary=%q", guest.Header().Get("Cache-Control"), guest.Header().Get("Vary"))
	}
	for _, ck := range guest.Result().Cookies() {
		if ck.Name == viewerCSRFCookie {
			t.Fatal("гость получил CSRF cookie главной")
		}
	}

	c.viewerLogin("a@example.com", "correct horse battery", "")
	empty := c.get("/")
	if empty.Header().Get("Cache-Control") != "private, no-store" || !strings.Contains(empty.Header().Get("Vary"), "Cookie") {
		t.Fatalf("кэш зрителя без прогресса: %q", empty.Header().Get("Cache-Control"))
	}
	if strings.Contains(empty.Body.String(), `id="continue"`) {
		t.Fatal("пустой блок нарисован")
	}
	if r := c.post("/account/progress/1", url.Values{"pos": {"120"}, "dur": {"1440"}}, progressHdr); r.Code != http.StatusNoContent {
		t.Fatal(r.Code)
	}
	// Досмотренная серия в блок не попадает.
	fv.progress[fv.ids["a@example.com"]][1] = [2]int{1420, 1440}
	if strings.Contains(c.get("/").Body.String(), `id="continue"`) {
		t.Fatal("досмотренная серия в блоке")
	}
	fv.progress[fv.ids["a@example.com"]][1] = [2]int{120, 1440}

	home := c.get("/")
	hb := home.Body.String()
	if home.Header().Get("Cache-Control") != "private, no-store" || !strings.Contains(home.Header().Get("Vary"), "Cookie") {
		t.Fatalf("кэш зрителя: %q", home.Header().Get("Cache-Control"))
	}
	for _, w := range []string{`id="continue"`, "Продолжить просмотр", `href="/anime/lantern/episodes/1"`, "серия 1", `value="8"`, `href="/account/history"`,
		`action="/account/continue/1"`, "Убрать", `aria-label="Убрать «Фонарь &lt;b&gt;», серия 1"`, `name="_csrf"`} {
		if !strings.Contains(hb, w) {
			t.Errorf("нет %q", w)
		}
	}
	if strings.Contains(hb, "<b>") {
		t.Error("название не экранировано")
	}

	// Гость и без CSRF — отказ; неверный id — 404.
	if r := c.post("/account/continue/1", url.Values{}, nil); r.Code != http.StatusForbidden {
		t.Fatalf("убрать без CSRF: %d", r.Code)
	}
	for _, p := range []string{"/account/continue/01", "/account/continue/0", "/account/continue/abc"} {
		csrfBad := csrfFrom(t, c.get("/").Body.String())
		if r := c.post(p, url.Values{"_csrf": {csrfBad}}, nil); r.Code != http.StatusNotFound {
			t.Errorf("%s: %d", p, r.Code)
		}
	}

	// Зритель B не видит прогресс A и не удаляет его.
	tb := fv.loginOther("b@example.com")
	ca := c.cookies[viewerCookieSecure]
	c.cookies[viewerCookieSecure] = &http.Cookie{Name: viewerCookieSecure, Value: tb}
	bb := c.get("/").Body.String()
	if strings.Contains(bb, `id="continue"`) || strings.Contains(bb, "/anime/lantern/episodes/1") {
		t.Fatal("B видит продолжение A")
	}
	if c.get("/").Header().Get("Cache-Control") != "private, no-store" {
		t.Fatal("кэш B")
	}
	csrfB := csrfFrom(t, c.get("/account").Body.String())
	if r := c.post("/account/continue/1", url.Values{"_csrf": {csrfB}}, nil); r.Code != http.StatusSeeOther || r.Header().Get("Location") != "/" {
		t.Fatalf("B убирает чужую карточку: %d %s", r.Code, r.Header().Get("Location"))
	}
	if fv.progress[fv.ids["a@example.com"]][1] != [2]int{120, 1440} {
		t.Fatalf("B изменил прогресс A: %v", fv.progress)
	}
	c.cookies[viewerCookieSecure] = ca

	// Убрать свою карточку: исчезает с главной, история и позиция остаются; новое сохранение возвращает карточку.
	csrfHide := csrfFrom(t, c.get("/").Body.String())
	if r := c.post("/account/continue/1", url.Values{"_csrf": {csrfHide}}, nil); r.Code != http.StatusSeeOther || r.Header().Get("Location") != "/" {
		t.Fatalf("убрать: %d %s", r.Code, r.Header().Get("Location"))
	}
	if fv.progress[fv.ids["a@example.com"]][1] != [2]int{120, 1440} {
		t.Fatalf("прогресс стёрт: %v", fv.progress)
	}
	gone := c.get("/")
	if strings.Contains(gone.Body.String(), `id="continue"`) || gone.Header().Get("Cache-Control") != "private, no-store" {
		t.Fatalf("карточка после скрытия:\n%s", gone.Body.String())
	}
	hb = c.get("/account/history").Body.String()
	if !strings.Contains(hb, "2:00 · 8%") || !strings.Contains(hb, `href="/anime/lantern/episodes/1"`) {
		t.Fatalf("история после скрытия:\n%s", hb)
	}
	if b := c.get("/anime/lantern/episodes/1").Body.String(); !strings.Contains(b, `data-resume="120"`) {
		t.Fatalf("позиция после скрытия:\n%s", b)
	}
	if r := c.post("/account/progress/1", url.Values{"pos": {"120"}, "dur": {"1440"}}, progressHdr); r.Code != http.StatusNoContent {
		t.Fatal(r.Code)
	}
	back := c.get("/").Body.String()
	if !strings.Contains(back, `id="continue"`) || !strings.Contains(back, `action="/account/continue/1"`) {
		t.Fatalf("карточка не вернулась после нового просмотра:\n%s", back)
	}

	// Скрыть блок.
	csrf := csrfFrom(t, c.get("/account").Body.String())
	if r := c.post("/account/watch-prefs", url.Values{"_csrf": {csrf}, "remember": {"1"}}, nil); r.Code != http.StatusSeeOther || r.Header().Get("Location") != "/account?ok=prefs" {
		t.Fatalf("скрыть: %d %s", r.Code, r.Header().Get("Location"))
	}
	if strings.Contains(c.get("/").Body.String(), `id="continue"`) {
		t.Fatal("блок при выключенном показе")
	}
	acc := c.get("/account?ok=prefs").Body.String()
	if !strings.Contains(acc, "Настройки просмотра сохранены.") || !strings.Contains(acc, `name="remember"`) {
		t.Fatal("форма настроек")
	}

	// Не запоминать: прогресс не пишется, data-save нет, предложена очистка.
	csrf = csrfFrom(t, c.get("/account").Body.String())
	if r := c.post("/account/watch-prefs", url.Values{"_csrf": {csrf}, "show_continue": {"1"}}, nil); r.Code != http.StatusSeeOther {
		t.Fatalf("не запоминать: %d", r.Code)
	}
	if r := c.post("/account/progress/1", url.Values{"pos": {"400"}, "dur": {"1440"}}, progressHdr); r.Code != http.StatusNoContent {
		t.Fatal(r.Code)
	}
	if fv.progress[fv.ids["a@example.com"]][1] != [2]int{120, 1440} {
		t.Fatalf("прогресс записан при выключенном запоминании: %v", fv.progress)
	}
	ep := c.get("/anime/lantern/episodes/1").Body.String()
	if strings.Contains(ep, `data-save="/account/progress/1"`) {
		t.Fatal("data-save при выключенном запоминании")
	}
	if !strings.Contains(c.get("/account").Body.String(), "Сохранение прогресса выключено") {
		t.Fatal("нет предложения очистить историю")
	}

	// Гость по-прежнему без чужих данных.
	delete(c.cookies, viewerCookieSecure)
	gb = c.get("/").Body.String()
	if strings.Contains(gb, `id="continue"`) || strings.Contains(gb, "Фонарь") {
		t.Fatal("гость после выхода увидел блок")
	}
	if c.get("/").Header().Get("Cache-Control") != "public, max-age=60" {
		t.Fatal("кэш гостя после выхода")
	}
	if r := c.post("/account/continue/1", url.Values{}, nil); r.Code != http.StatusForbidden {
		t.Fatalf("гость убрать без CSRF: %d", r.Code)
	}
}

func watchProgressFlags() flags.File {
	return flags.File{Flags: map[string]flags.Flag{"watch_progress": {Level: "L3", Default: true}}}
}

func TestTitleContinueButtonAndClear(t *testing.T) {
	c, fv := viewerClient(t, func(d *Deps) { d.Flags = watchProgressFlags() })
	fv.add("a@example.com", "correct horse battery")
	fv.add("b@example.com", "correct horse battery")

	// Гость — кнопки нет, CSRF cookie не ставим.
	guest := c.get("/anime/lantern")
	gb := guest.Body.String()
	if guest.Code != 200 || strings.Contains(gb, "title-continue") || strings.Contains(gb, "Удалить прогресс") {
		t.Fatalf("гость:\n%s", gb)
	}
	for _, ck := range guest.Result().Cookies() {
		if ck.Name == viewerCSRFCookie {
			t.Fatal("гость получил CSRF cookie страницы тайтла")
		}
	}

	c.viewerLogin("a@example.com", "correct horse battery", "")
	if strings.Contains(c.get("/anime/lantern").Body.String(), "title-continue") {
		t.Fatal("кнопка без прогресса")
	}

	uid := fv.ids["a@example.com"]
	fv.mu.Lock()
	fv.progress = map[int64]map[int64][2]int{uid: {1: {120, 1000}}}
	fv.updated = map[int64]map[int64]time.Time{uid: {1: time.Unix(1000, 0)}}
	fv.mu.Unlock()
	r := c.get("/anime/lantern")
	b := r.Body.String()
	if r.Header().Get("Cache-Control") != "private, no-store" {
		t.Fatalf("кэш: %q", r.Header().Get("Cache-Control"))
	}
	if !strings.Contains(b, `class="title-continue"`) || !strings.Contains(b, `href="/anime/lantern/episodes/1"`) || !strings.Contains(b, "Продолжить: серия 1") {
		t.Fatalf("середина:\n%s", b)
	}
	if !strings.Contains(b, `action="/account/history/title/lantern/clear"`) || !strings.Contains(b, "Удалить прогресс") {
		t.Fatalf("нет очистки:\n%s", b)
	}

	// ≥90% — следующая серия.
	fv.mu.Lock()
	fv.progress[uid][1] = [2]int{900, 1000}
	fv.mu.Unlock()
	b = c.get("/anime/lantern").Body.String()
	if !strings.Contains(b, `href="/anime/lantern/episodes/2"`) || !strings.Contains(b, "Продолжить: серия 2") {
		t.Fatalf("следующая:\n%s", b)
	}

	// Последняя досмотрена — кнопки нет, очистка есть.
	fv.mu.Lock()
	fv.progress[uid] = map[int64][2]int{2: {950, 1000}}
	fv.updated[uid] = map[int64]time.Time{2: time.Unix(2000, 0)}
	fv.mu.Unlock()
	b = c.get("/anime/lantern").Body.String()
	if strings.Contains(b, "title-continue") || !strings.Contains(b, "Удалить прогресс") {
		t.Fatalf("последняя досмотрена:\n%s", b)
	}

	// Очистка без CSRF — 403; с CSRF — редирект на тайтл, прогресс A пуст, B не тронут.
	fv.mu.Lock()
	fv.progress[uid][1] = [2]int{120, 1000}
	bUID := fv.ids["b@example.com"]
	if fv.progress[bUID] == nil {
		fv.progress[bUID] = map[int64][2]int{}
	}
	fv.progress[bUID][1] = [2]int{40, 1000}
	fv.mu.Unlock()
	if r := c.post("/account/history/title/lantern/clear", url.Values{"from": {"title"}}, nil); r.Code != http.StatusForbidden {
		t.Fatalf("без CSRF: %d", r.Code)
	}
	csrf := csrfFrom(t, c.get("/anime/lantern").Body.String())
	if r := c.post("/account/history/title/lantern/clear", url.Values{"_csrf": {csrf}, "from": {"title"}}, nil); r.Code != http.StatusSeeOther || r.Header().Get("Location") != "/anime/lantern?ok=progress_cleared" {
		t.Fatalf("очистка тайтла: %d %s", r.Code, r.Header().Get("Location"))
	}
	b = c.get("/anime/lantern?ok=progress_cleared").Body.String()
	if !strings.Contains(b, "Прогресс этого тайтла удалён.") || strings.Contains(b, "title-continue") {
		t.Fatalf("после очистки:\n%s", b)
	}
	fv.mu.Lock()
	defer fv.mu.Unlock()
	if len(fv.progress[uid]) != 0 {
		t.Fatalf("прогресс A не удалён: %v", fv.progress[uid])
	}
	if fv.progress[bUID][1] != [2]int{40, 1000} {
		t.Fatalf("задет прогресс B: %v", fv.progress[bUID])
	}
}

func TestTitleContinueFlagOffStaffUnconfirmed(t *testing.T) {
	// Флаг выключен — кнопки нет даже с прогрессом; сохранение из плеера работает.
	c, fv := viewerClient(t, nil)
	fv.add("a@example.com", "correct horse battery")
	c.viewerLogin("a@example.com", "correct horse battery", "")
	uid := fv.ids["a@example.com"]
	fv.mu.Lock()
	fv.progress = map[int64]map[int64][2]int{uid: {1: {120, 1000}}}
	fv.mu.Unlock()
	if b := c.get("/anime/lantern").Body.String(); strings.Contains(b, "title-continue") || strings.Contains(b, "Удалить прогресс") {
		t.Fatalf("флаг выключен:\n%s", b)
	}
	if r := c.post("/account/history/title/lantern/clear", url.Values{}, nil); r.Code != http.StatusNotFound {
		t.Fatalf("маршрут при выключенном флаге: %d", r.Code)
	}

	c2, fv2 := viewerClient(t, func(d *Deps) { d.Flags = watchProgressFlags() })
	fv2.add("a@example.com", "correct horse battery")
	c2.viewerLogin("a@example.com", "correct horse battery", "")
	uid = fv2.ids["a@example.com"]
	fv2.mu.Lock()
	fv2.progress = map[int64]map[int64][2]int{uid: {1: {120, 1000}}}
	fv2.mu.Unlock()

	// Неподтверждённый — нет кнопки и data-save.
	fv2.unconf["a@example.com"] = true
	body := c2.get("/anime/lantern").Body.String()
	ep := c2.get("/anime/lantern/episodes/1").Body.String()
	if strings.Contains(body, "title-continue") || strings.Contains(ep, `data-save="/account/progress/1"`) {
		t.Fatal("неподтверждённый увидел продолжение")
	}
	delete(fv2.unconf, "a@example.com")

	// Персонал с MFA — нет кнопки, data-save и записи прогресса.
	login(t, c2)
	body = c2.get("/anime/lantern").Body.String()
	ep = c2.get("/anime/lantern/episodes/1").Body.String()
	if strings.Contains(body, "title-continue") || strings.Contains(ep, `data-save=`) {
		t.Fatal("персонал увидел продолжение")
	}
	fv2.mu.Lock()
	delete(fv2.progress, uid)
	fv2.mu.Unlock()
	if r := c2.post("/account/progress/1", url.Values{"pos": {"120"}, "dur": {"1000"}}, progressHdr); r.Code != http.StatusNoContent {
		t.Fatalf("POST персонала: %d", r.Code)
	}
	fv2.mu.Lock()
	defer fv2.mu.Unlock()
	if len(fv2.progress[uid]) != 0 {
		t.Fatalf("персонал записал прогресс: %v", fv2.progress[uid])
	}
}

func TestPlayerJSSendsBeaconAndKeepalive(t *testing.T) {
	js, err := os.ReadFile("../../web/static/player.js")
	if err != nil {
		t.Fatal(err)
	}
	s := string(js)
	for _, w := range []string{"sendBeacon", "keepalive", "X-HP-Progress", "15000"} {
		if !strings.Contains(s, w) {
			t.Errorf("player.js: нет %q", w)
		}
	}
}
