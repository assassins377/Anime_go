package server

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"testing"

	"goanime/internal/flags"
	"goanime/internal/ratelimit"
	"goanime/internal/viewer"
	"goanime/web/view"
)

// ratedPages — fakePages со сводкой оценок (как catalog.Service при флаге ratings).
type ratedPages struct{ fakePages }

func (p ratedPages) Anime(ctx context.Context, slug string) (view.AnimePage, error) {
	a, err := p.fakePages.Anime(ctx, slug)
	if err == nil {
		a.ID = 1
		a.Rating = view.RatingBlock{On: true, Summary: view.RatingSummary{Votes: 128, Score: "4.3"}}
	}
	return a, err
}

// fakeRatings — оценки по user_id сессии; blocked — тайтлы, недоступные в стране зрителя.
type fakeRatings struct {
	fv      *fakeViewers
	mu      sync.Mutex
	scores  map[int64]map[string]int
	blocked map[string]bool
}

func (f *fakeRatings) RateAnime(_ context.Context, tok, slug string, score int, _ string) error {
	f.fv.mu.Lock()
	u, ok := f.fv.uid(tok)
	e := f.fv.sessions[tok]
	unconf := f.fv.unconf[e]
	f.fv.mu.Unlock()
	if !ok {
		return viewer.ErrNoSession
	}
	if unconf {
		return viewer.ErrUnconfirmed
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.scores[u] == nil {
		f.scores[u] = map[string]int{}
	}
	if score == 0 {
		delete(f.scores[u], slug)
		return nil
	}
	if slug != "lantern" || f.blocked[slug] {
		return viewer.ErrNotFound
	}
	f.scores[u][slug] = score
	return nil
}

func (f *fakeRatings) AnimeRating(_ context.Context, tok string, _ int64, _ string) (int, bool, error) {
	f.fv.mu.Lock()
	u, ok := f.fv.uid(tok)
	f.fv.mu.Unlock()
	if !ok {
		return 0, false, viewer.ErrNoSession
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.scores[u]["lantern"], !f.blocked["lantern"], nil
}

var ratingsOnFlags = flags.File{CurrentLevel: "L3", Flags: map[string]flags.Flag{"ratings": {Level: "L3", Default: true}}}

func ratingsClient(t *testing.T, on bool, lim *ratelimit.Limiter) (*adminClient, *fakeViewers, *fakeRatings) {
	t.Helper()
	var fr *fakeRatings
	c, fv := viewerClient(t, func(d *Deps) {
		d.Pages = ratedPages{}
		if on {
			d.Flags = ratingsOnFlags
		}
		if lim == nil {
			lim = ratelimit.New(1000, 1000, 10, nil) // лимит проверяет TestRatingsRateLimit
		}
		d.RatingLimiter = lim
		fr = &fakeRatings{fv: d.Viewers.(*fakeViewers), scores: map[int64]map[string]int{}, blocked: map[string]bool{}}
		d.Ratings = fr
	})
	return c, fv, fr
}

func TestRatingsFlagOffNoRoutes(t *testing.T) {
	c, fv, fr := ratingsClient(t, false, nil)
	fv.add("a@example.com", "correct horse battery")
	c.viewerLogin("a@example.com", "correct horse battery", "")
	tok := csrfFrom(t, c.get("/account").Body.String())
	for _, p := range []string{"/account/ratings/lantern", "/account/ratings/no-such"} {
		if r := c.post(p, url.Values{"_csrf": {tok}, "score": {"4"}}, nil); r.Code != http.StatusNotFound {
			t.Errorf("флаг выключен: POST %s → %d", p, r.Code)
		}
	}
	if len(fr.scores) != 0 {
		t.Fatal("оценка записана при выключенном флаге")
	}
	for _, br := range []bool{true, false} {
		if !br {
			delete(c.cookies, viewerCookieSecure)
		}
		b := c.get("/anime/lantern").Body.String()
		for _, s := range []string{`id="rating"`, "★", "Оценка", "/account/ratings/", "4.3"} {
			if strings.Contains(b, s) {
				t.Errorf("флаг выключен (вошёл=%v): на странице %q", br, s)
			}
		}
	}
}

func TestRatingsHTTP(t *testing.T) {
	c, fv, fr := ratingsClient(t, true, nil)
	fv.add("a@example.com", "correct horse battery")
	fv.add("b@example.com", "correct horse battery")

	// Гость: средняя, ссылка на вход с возвратом, формы и Set-Cookie нет.
	g := c.get("/anime/lantern")
	gb := g.Body.String()
	for _, w := range []string{`id="rating"`, "<strong>4.3</strong>", "из 5 · 128 оценок", `href="#rating"`, "Гость оценку не сохраняет",
		`href="/account/login?next=%2Fanime%2Flantern"`} {
		if !strings.Contains(gb, w) {
			t.Errorf("гость: нет %q", w)
		}
	}
	if strings.Contains(gb, `name="score"`) || len(g.Result().Cookies()) != 0 {
		t.Fatal("гостю форма или cookie")
	}
	if g.Header().Get("Cache-Control") == "private, no-store" {
		t.Fatal("гостевая страница помечена как личная")
	}
	if r := c.post("/account/ratings/lantern", url.Values{"score": {"4"}}, nil); r.Code != http.StatusForbidden {
		t.Fatalf("гость без CSRF: %d", r.Code)
	}

	// Зритель A: форма из 5 кнопок-звёзд, личная страница.
	c.viewerLogin("a@example.com", "correct horse battery", "")
	r := c.get("/anime/lantern")
	b := r.Body.String()
	if r.Header().Get("Cache-Control") != "private, no-store" || !strings.Contains(r.Header().Get("Vary"), "Cookie") {
		t.Fatalf("кэш зрителя: %q %q", r.Header().Get("Cache-Control"), r.Header().Get("Vary"))
	}
	if strings.Count(b, `name="score" value="`) != 5 || !strings.Contains(b, `aria-label="Поставить 5 из 5"`) || strings.Contains(b, "Снять оценку") {
		t.Fatalf("форма оценки:\n%s", b)
	}
	tok := csrfFrom(t, b)
	if r := c.post("/account/ratings/lantern", url.Values{"score": {"4"}}, nil); r.Code != http.StatusForbidden {
		t.Fatalf("без CSRF: %d", r.Code)
	}
	if r := c.post("/account/ratings/lantern", url.Values{"_csrf": {tok}, "score": {"4"}, "user_id": {"2"}}, nil); r.Code != http.StatusSeeOther || r.Header().Get("Location") != "/anime/lantern#rating" {
		t.Fatalf("оценка: %d %s", r.Code, r.Header().Get("Location"))
	}
	if fr.scores[fv.ids["a@example.com"]]["lantern"] != 4 || fr.scores[fv.ids["b@example.com"]]["lantern"] != 0 {
		t.Fatalf("оценка записана не туда: %v", fr.scores)
	}
	b = c.get("/anime/lantern").Body.String()
	if !strings.Contains(b, "Ваша оценка: <strong>4</strong>") || !strings.Contains(b, `aria-pressed="true"`) || strings.Count(b, `class="rating-btn on"`) != 4 || !strings.Contains(b, "Снять оценку") {
		t.Fatalf("после оценки:\n%s", b)
	}
	// Неверные значения — 400; неверный или недоступный тайтл — 404.
	for _, v := range []string{"6", "10", "11", "-1", "04", "x", "", "1e1"} {
		if r := c.post("/account/ratings/lantern", url.Values{"_csrf": {tok}, "score": {v}}, nil); r.Code != http.StatusBadRequest {
			t.Errorf("score=%q: %d", v, r.Code)
		}
	}
	for _, p := range []string{"/account/ratings/no-such", "/account/ratings/BAD_slug", "/account/ratings/" + strings.Repeat("a", 129)} {
		if r := c.post(p, url.Values{"_csrf": {tok}, "score": {"5"}}, nil); r.Code != http.StatusNotFound {
			t.Errorf("%s: %d", p, r.Code)
		}
	}
	// Снять оценку.
	if r := c.post("/account/ratings/lantern", url.Values{"_csrf": {tok}, "score": {"0"}}, nil); r.Code != http.StatusSeeOther {
		t.Fatalf("снять: %d", r.Code)
	}
	if fr.scores[fv.ids["a@example.com"]]["lantern"] != 0 {
		t.Fatal("оценка не снята")
	}

	// Недоступен в стране зрителя: формы нет, запись — 404.
	fr.blocked["lantern"] = true
	if b := c.get("/anime/lantern").Body.String(); !strings.Contains(b, "когда он доступен для просмотра") || strings.Contains(b, `name="score" value="5"`) {
		t.Fatalf("недоступен:\n%s", b)
	}
	if r := c.post("/account/ratings/lantern", url.Values{"_csrf": {tok}, "score": {"5"}}, nil); r.Code != http.StatusNotFound {
		t.Fatalf("недоступен: %d", r.Code)
	}
	delete(fr.blocked, "lantern")

	// Неподтверждённый адрес: формы нет, запись — 403.
	fv.unconf["a@example.com"] = true
	if b := c.get("/anime/lantern").Body.String(); !strings.Contains(b, "Подтвердите адрес почты") || strings.Contains(b, `name="score"`) {
		t.Fatalf("неподтверждённый:\n%s", b)
	}
	if r := c.post("/account/ratings/lantern", url.Values{"_csrf": {tok}, "score": {"5"}}, nil); r.Code != http.StatusForbidden {
		t.Fatalf("неподтверждённый: %d", r.Code)
	}
	delete(fv.unconf, "a@example.com")

	// IDOR: B снимает «оценку» с формой user_id=A — меняется только своё.
	if r := c.post("/account/ratings/lantern", url.Values{"_csrf": {tok}, "score": {"3"}}, nil); r.Code != http.StatusSeeOther {
		t.Fatal(r.Code)
	}
	tb := fv.loginOther("b@example.com")
	ca := c.cookies[viewerCookieSecure]
	c.cookies[viewerCookieSecure] = &http.Cookie{Name: viewerCookieSecure, Value: tb}
	if b := c.get("/anime/lantern").Body.String(); strings.Contains(b, "Ваша оценка: <strong>3</strong>") {
		t.Fatal("B видит оценку A")
	}
	if r := c.post("/account/ratings/lantern", url.Values{"_csrf": {tok}, "score": {"0"}, "user_id": {"1"}}, nil); r.Code != http.StatusSeeOther {
		t.Fatal(r.Code)
	}
	if fr.scores[fv.ids["a@example.com"]]["lantern"] != 3 {
		t.Fatal("B снял оценку A")
	}
	c.cookies[viewerCookieSecure] = ca

	// Сессия истекла: на вход с возвратом на тайтл.
	delete(c.cookies, viewerCookieSecure)
	if r := c.post("/account/ratings/lantern", url.Values{"_csrf": {tok}, "score": {"5"}}, nil); r.Code != http.StatusSeeOther || r.Header().Get("Location") != "/account/login?next=%2Fanime%2Flantern" {
		t.Fatalf("без сессии: %d %s", r.Code, r.Header().Get("Location"))
	}
}

func TestRatingsRateLimit(t *testing.T) {
	c, fv, _ := ratingsClient(t, true, ratelimit.New(0.001, 2, 10, nil))
	fv.add("a@example.com", "correct horse battery")
	c.viewerLogin("a@example.com", "correct horse battery", "")
	tok := csrfFrom(t, c.get("/anime/lantern").Body.String())
	for i, want := range []int{http.StatusSeeOther, http.StatusSeeOther, http.StatusTooManyRequests} {
		r := c.post("/account/ratings/lantern", url.Values{"_csrf": {tok}, "score": {"5"}}, nil)
		if r.Code != want {
			t.Fatalf("запрос %d: %d", i+1, r.Code)
		}
		if want == http.StatusTooManyRequests && r.Header().Get("Retry-After") == "" {
			t.Fatal("нет Retry-After")
		}
	}
}
