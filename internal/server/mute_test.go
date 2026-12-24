package server

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"goanime/internal/flags"
	"goanime/internal/mute"
	"goanime/web/view"
)

// memMutes — пользовательский mute в памяти для HTTP-тестов (ADR 0094).
type memMutes struct {
	mu        sync.Mutex
	sets      map[int64]map[int64]bool
	emails    map[int64]string // почта зрителя: не должна попадать ни в список, ни в HTML
	names     map[int64]string
	epAuthor  map[int64]int64
	artAuthor map[int64]int64
	profiles  map[string]int64
}

func newMemMutes() *memMutes {
	return &memMutes{
		sets: map[int64]map[int64]bool{}, emails: map[int64]string{2: "bob-secret@example.com", 3: "carol-secret@example.com"},
		names: map[int64]string{2: "Боб", 3: "Кэрол"}, epAuthor: map[int64]int64{10: 2, 11: 3, 12: 1},
		artAuthor: map[int64]int64{20: 2, 21: 3}, profiles: map[string]int64{testPublicID: 2},
	}
}

func (f *memMutes) Mute(_ context.Context, v, t int64) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if v == t {
		return mute.ErrSelf
	}
	if f.sets[v] == nil {
		f.sets[v] = map[int64]bool{}
	}
	if !f.sets[v][t] && len(f.sets[v]) >= mute.MaxMutes {
		return mute.ErrLimit
	}
	f.sets[v][t] = true
	return nil
}

func (f *memMutes) Unmute(_ context.Context, v, t int64) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.sets[v], t)
	return nil
}

func (f *memMutes) EpisodeCommentAuthor(_ context.Context, slug string, n int, id int64) (int64, error) {
	if a, ok := f.epAuthor[id]; ok && slug == "lantern" && n == 1 {
		return a, nil
	}
	return 0, mute.ErrNotFound
}

func (f *memMutes) ArticleCommentAuthor(_ context.Context, slug string, id int64) (int64, error) {
	if a, ok := f.artAuthor[id]; ok && slug == "hello" {
		return a, nil
	}
	return 0, mute.ErrNotFound
}

func (f *memMutes) ProfileTarget(_ context.Context, code string) (int64, error) {
	if id, ok := f.profiles[code]; ok {
		return id, nil
	}
	return 0, mute.ErrNotFound
}

func (f *memMutes) MutedSet(_ context.Context, v int64) (map[int64]bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := map[int64]bool{}
	for k, ok := range f.sets[v] {
		if ok {
			out[k] = true
		}
	}
	return out, nil
}

func (f *memMutes) List(_ context.Context, v int64, page, per int) ([]mute.Entry, bool, error) {
	set, _ := f.MutedSet(context.Background(), v)
	var ids []int64
	for id := range set {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	var out []mute.Entry
	for _, id := range ids {
		out = append(out, mute.Entry{UserID: id, Nickname: f.names[id], CreatedAt: time.Now()})
	}
	return out, false, nil
}

func (f *memMutes) Count(_ context.Context, v int64) (int64, error) {
	set, _ := f.MutedSet(context.Background(), v)
	return int64(len(set)), nil
}

var _ UserMutes = (*memMutes)(nil)

// muteEpisodeComments — нить серии: комментарии Боба (10) и Кэрол (11).
type muteEpisodeComments struct{ fakeEpisodeComments }

func (muteEpisodeComments) Thread(_ context.Context, slug string, n, uid int64, _ string) (view.CommentThread, error) {
	return view.CommentThread{Allowed: true, AnimeSlug: slug, Number: int(n), Comments: []view.Comment{
		{ID: 10, AuthorID: 2, Author: "Боб", Body: "текст комментария Боба", Own: uid == 2},
		{ID: 11, AuthorID: 3, Author: "Кэрол", Body: "текст комментария Кэрол", Own: uid == 3},
	}}, nil
}

func muteFlags(on bool) flags.File {
	return flags.File{CurrentLevel: "L1", Flags: map[string]flags.Flag{
		"auth_ui":          {Level: "L2", Default: true},
		"episode_comments": {Level: "L4", Default: true, Exception: "docs/adr/x.md", ExceptionUntil: "2027-02-11"},
		"articles":         {Level: "L4", Default: true, Exception: "docs/adr/x.md", ExceptionUntil: "2027-02-11"},
		"public_profiles":  {Level: "L3", Default: true, Exception: "docs/adr/x.md", ExceptionUntil: "2027-02-11"},
		"user_mute":        {Level: "L4", Default: on, Exception: "docs/adr/0095-user-mute-flag-exception.md", ExceptionUntil: "2027-02-11"},
	}}
}

type muteEnv struct {
	c  *adminClient
	fv *fakeViewers
	fm *memMutes
}

func muteClient(t *testing.T, on bool) *muteEnv {
	t.Helper()
	fm := newMemMutes()
	fa := newFakeArticles()
	p := fa.pages["hello"]
	p.Comments = []view.ArticleComment{
		{ID: 20, AuthorID: 2, Author: "Боб", Body: "статья: комментарий Боба"},
		{ID: 21, AuthorID: 3, Author: "Кэрол", Body: "статья: комментарий Кэрол"},
	}
	fa.pages["hello"] = p
	c, fv := viewerClient(t, func(d *Deps) {
		d.Flags = muteFlags(on)
		d.Mutes = fm
		d.Comments = &muteEpisodeComments{}
		d.Articles = fa
		d.AdminArticles = newFakeAdminArticles()
	})
	for _, e := range []string{"alice@example.com", "bob@example.com", "carol@example.com"} {
		fv.add(e, "correct horse battery")
	}
	fv.setProfile("bob@example.com", testPublicID, "био Боба", "", true)
	return &muteEnv{c: c, fv: fv, fm: fm}
}

func (e *muteEnv) login(email string) {
	e.c.viewerLogin(email, "correct horse battery", "")
}

func (e *muteEnv) logout() {
	delete(e.c.cookies, "goanime_viewer")
	for n := range e.c.cookies {
		if strings.Contains(n, "viewer") {
			delete(e.c.cookies, n)
		}
	}
}

func body(t *testing.T, e *muteEnv, path string) string {
	t.Helper()
	r := e.c.get(path)
	if r.Code != http.StatusOK {
		t.Fatalf("GET %s: %d", path, r.Code)
	}
	return r.Body.String()
}

func TestUserMuteHidesCommentsOnlyForMutingViewer(t *testing.T) {
	e := muteClient(t, true)
	c := e.c
	e.login("alice@example.com")
	ep := body(t, e, "/anime/lantern/episodes/1")
	if !strings.Contains(ep, "текст комментария Боба") || !strings.Contains(ep, `/comments/10/mute`) {
		t.Fatalf("до mute: нет комментария Боба или кнопки:\n%s", clip(ep))
	}
	tok := csrfFrom(t, ep)

	// Без CSRF — отказ.
	if r := c.post("/anime/lantern/episodes/1/comments/10/mute", url.Values{}, nil); r.Code != http.StatusForbidden {
		t.Fatalf("mute без CSRF: %d, ждали 403", r.Code)
	}
	// Скрыть себя (свой комментарий 12) — 403.
	e.fm.epAuthor[12] = 1

	// Алиса скрывает Боба из комментария серии.
	r := c.post("/anime/lantern/episodes/1/comments/10/mute", url.Values{"_csrf": {tok}}, nil)
	if r.Code != http.StatusSeeOther || !strings.HasPrefix(r.Header().Get("Location"), "/anime/lantern/episodes/1?ok=user_muted") {
		t.Fatalf("mute: %d %s", r.Code, r.Header().Get("Location"))
	}
	// Повтор идемпотентен.
	if r := c.post("/anime/lantern/episodes/1/comments/10/mute", url.Values{"_csrf": {tok}}, nil); r.Code != http.StatusSeeOther {
		t.Fatalf("повтор mute: %d", r.Code)
	}
	if set, _ := e.fm.MutedSet(context.Background(), 1); len(set) != 1 || !set[2] {
		t.Fatalf("набор Алисы: %v", set)
	}

	check := func(who, page, bobText string) {
		t.Helper()
		b := body(t, e, page)
		hidden := !strings.Contains(b, bobText) && strings.Contains(b, "Комментарий скрытого пользователя")
		switch who {
		case "alice":
			if !hidden {
				t.Errorf("%s %s: комментарий Боба должен быть заглушкой:\n%s", who, page, clip(b))
			}
		default:
			if strings.Contains(b, "Комментарий скрытого пользователя") || !strings.Contains(b, bobText) {
				t.Errorf("%s %s: комментарий Боба должен быть виден:\n%s", who, page, clip(b))
			}
		}
		if !strings.Contains(b, "Кэрол") {
			t.Errorf("%s %s: комментарий Кэрол пропал", who, page)
		}
	}
	check("alice", "/anime/lantern/episodes/1", "текст комментария Боба")
	check("alice", "/articles/hello", "статья: комментарий Боба")

	// Список Алисы: ник без почты.
	lst := body(t, e, "/account/mutes")
	if !strings.Contains(lst, "Боб") || strings.Contains(lst, "bob-secret@example.com") || strings.Contains(lst, "Кэрол") {
		t.Fatalf("/account/mutes:\n%s", clip(lst))
	}

	// Другой зритель (Кэрол) видит комментарии Боба и пустой свой список.
	e.logout()
	e.login("carol@example.com")
	check("carol", "/anime/lantern/episodes/1", "текст комментария Боба")
	check("carol", "/articles/hello", "статья: комментарий Боба")
	if b := body(t, e, "/account/mutes"); strings.Contains(b, "Боб") {
		t.Fatalf("изоляция /account/mutes: Кэрол видит список Алисы:\n%s", clip(b))
	}
	// Кэрол не может снять чужое скрытие через /account/mutes.
	ctok := csrfFrom(t, body(t, e, "/account"))
	c.post("/account/mutes/2/unmute", url.Values{"_csrf": {ctok}}, nil)
	if set, _ := e.fm.MutedSet(context.Background(), 1); !set[2] {
		t.Fatal("Кэрол сняла скрытие Алисы")
	}

	// Гость: статьи только для вошедших — 303 на вход; на странице серии нет кнопок mute.
	e.logout()
	if r := c.get("/articles/hello"); r.Code != http.StatusSeeOther || !strings.HasPrefix(r.Header().Get("Location"), "/account/login") {
		t.Fatalf("гость /articles/hello: %d %s", r.Code, r.Header().Get("Location"))
	}
	eb := body(t, e, "/anime/lantern/episodes/1")
	if strings.Contains(eb, "comment-mute") || strings.Contains(eb, "Комментарий скрытого пользователя") {
		t.Fatalf("гость на серии:\n%s", clip(eb))
	}
	if r := c.get("/account/mutes"); r.Code != http.StatusSeeOther || !strings.HasPrefix(r.Header().Get("Location"), "/account/login") {
		t.Fatalf("гость /account/mutes: %d %s", r.Code, r.Header().Get("Location"))
	}

	// Снятие скрытия возвращает комментарии сразу.
	e.login("alice@example.com")
	ep = body(t, e, "/anime/lantern/episodes/1")
	if !strings.Contains(ep, `/comments/10/unmute`) {
		t.Fatalf("в заглушке нет кнопки снятия:\n%s", clip(ep))
	}
	tok = csrfFrom(t, ep)
	if r := c.post("/anime/lantern/episodes/1/comments/10/unmute", url.Values{"_csrf": {tok}}, nil); r.Code != http.StatusSeeOther {
		t.Fatalf("unmute: %d", r.Code)
	}
	if b := body(t, e, "/anime/lantern/episodes/1"); !strings.Contains(b, "текст комментария Боба") || strings.Contains(b, "Комментарий скрытого пользователя") {
		t.Fatalf("после unmute комментарий не вернулся:\n%s", clip(b))
	}
	if b := body(t, e, "/articles/hello"); !strings.Contains(b, "статья: комментарий Боба") {
		t.Fatal("после unmute комментарий статьи не вернулся")
	}

	// Комментарий статьи: mute и снятие через /account/mutes.
	atok := csrfFrom(t, body(t, e, "/articles/hello"))
	if r := c.post("/articles/hello/comments/20/mute", url.Values{"_csrf": {atok}}, nil); r.Code != http.StatusSeeOther {
		t.Fatalf("mute из статьи: %d", r.Code)
	}
	if b := body(t, e, "/anime/lantern/episodes/1"); strings.Contains(b, "текст комментария Боба") {
		t.Fatal("mute из статьи не скрыл комментарий серии")
	}
	lst = body(t, e, "/account/mutes")
	ltok := csrfFrom(t, lst)
	if r := c.post("/account/mutes/2/unmute", url.Values{}, nil); r.Code != http.StatusForbidden {
		t.Fatalf("unmute из списка без CSRF: %d", r.Code)
	}
	if r := c.post("/account/mutes/2/unmute", url.Values{"_csrf": {ltok}}, nil); r.Code != http.StatusSeeOther {
		t.Fatalf("unmute из списка: %d", r.Code)
	}
	if set, _ := e.fm.MutedSet(context.Background(), 1); len(set) != 0 {
		t.Fatalf("после снятия из списка: %v", set)
	}

	// Скрыть себя — 403.
	if r := c.post("/anime/lantern/episodes/1/comments/12/mute", url.Values{"_csrf": {tok}}, nil); r.Code != http.StatusForbidden {
		t.Fatalf("self-mute: %d, ждали 403", r.Code)
	}
	// Несуществующий комментарий — 404.
	if r := c.post("/anime/lantern/episodes/1/comments/999/mute", url.Values{"_csrf": {tok}}, nil); r.Code != http.StatusNotFound {
		t.Fatalf("нет комментария: %d", r.Code)
	}
}

func TestUserMuteProfileCSRFAndCookie(t *testing.T) {
	e := muteClient(t, true)
	c := e.c
	e.login("alice@example.com")
	p := body(t, e, "/u/"+testPublicID)
	if !strings.Contains(p, "/u/"+testPublicID+"/mute") {
		t.Fatalf("нет кнопки mute на профиле:\n%s", clip(p))
	}
	ck := c.cookies[profileCSRFCookie]
	if ck == nil || ck.Path != "/u" {
		t.Fatalf("cookie %s: %+v, ждали Path=/u", profileCSRFCookie, ck)
	}
	if r := c.post("/u/"+testPublicID+"/mute", url.Values{}, nil); r.Code != http.StatusForbidden {
		t.Fatalf("профиль mute без CSRF: %d", r.Code)
	}
	tok := csrfFrom(t, p)
	if r := c.post("/u/"+testPublicID+"/mute", url.Values{"_csrf": {tok}}, nil); r.Code != http.StatusSeeOther {
		t.Fatalf("профиль mute: %d", r.Code)
	}
	if set, _ := e.fm.MutedSet(context.Background(), 1); !set[2] {
		t.Fatal("mute с профиля не записан")
	}
	if b := body(t, e, "/anime/lantern/episodes/1"); strings.Contains(b, "текст комментария Боба") {
		t.Fatal("mute с профиля не скрыл комментарии")
	}
	p = body(t, e, "/u/"+testPublicID)
	if !strings.Contains(p, "/u/"+testPublicID+"/unmute") {
		t.Fatalf("на профиле нет снятия:\n%s", clip(p))
	}
	if r := c.post("/u/"+testPublicID+"/unmute", url.Values{"_csrf": {csrfFrom(t, p)}}, nil); r.Code != http.StatusSeeOther {
		t.Fatalf("профиль unmute: %d", r.Code)
	}
	if set, _ := e.fm.MutedSet(context.Background(), 1); len(set) != 0 {
		t.Fatal("unmute с профиля не сработал")
	}
	// Гость кнопки не видит.
	e.logout()
	if b := body(t, e, "/u/"+testPublicID); strings.Contains(b, "profile-mute") {
		t.Fatal("гость видит кнопку mute на профиле")
	}
}

func TestUserMuteFlagOff(t *testing.T) {
	e := muteClient(t, false)
	c := e.c
	e.login("alice@example.com")
	_ = e.fm.Mute(context.Background(), 1, 2)
	for _, p := range []string{"/anime/lantern/episodes/1", "/articles/hello", "/u/" + testPublicID, "/account"} {
		b := body(t, e, p)
		for _, bad := range []string{"comment-mute", "profile-mute", "/account/mutes", "Комментарий скрытого пользователя"} {
			if strings.Contains(b, bad) {
				t.Errorf("флаг выключен: %s содержит %q", p, bad)
			}
		}
	}
	if b := body(t, e, "/anime/lantern/episodes/1"); !strings.Contains(b, "текст комментария Боба") {
		t.Fatal("флаг выключен: комментарий должен быть виден")
	}
	for _, p := range []string{"/account/mutes"} {
		if r := c.get(p); r.Code != http.StatusNotFound {
			t.Errorf("флаг выключен: GET %s → %d", p, r.Code)
		}
	}
	for _, p := range []string{"/account/mutes/2/unmute", "/anime/lantern/episodes/1/comments/10/mute", "/anime/lantern/episodes/1/comments/10/unmute",
		"/articles/hello/comments/20/mute", "/articles/hello/comments/20/unmute", "/u/" + testPublicID + "/mute", "/u/" + testPublicID + "/unmute"} {
		if r := c.post(p, url.Values{}, nil); r.Code != http.StatusNotFound {
			t.Errorf("флаг выключен: POST %s → %d", p, r.Code)
		}
	}
}

var _ = fmt.Sprint
