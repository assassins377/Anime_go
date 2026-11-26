package server

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sort"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"

	"goanime/internal/db"
	"goanime/internal/manage"
)

// fakeAdminCatalog — каталог в памяти; журнал — список действий.
type fakeAdminCatalog struct {
	terms   map[manage.TermKind][]manage.Term
	links   map[int64]*manage.Links
	posters bool
	lastImg []byte
	anime   map[int64]*db.AdminGetAnimeRow
	eps     map[int64]*db.AdminGetEpisodeRow
	n       int64
	log     []string
	// noRights — SetEpisodePublished(true) отвечает ErrNoRights (ADR 0015).
	noRights bool
	// publishOff — SetAnimePublished/SetEpisodePublished(true) отвечают ErrPublishOff (ADR 0020).
	publishOff bool
	framesOn   bool
	frames     map[int64][]manage.FrameItem
	nextFrame  int64
	pubOK      map[int64]bool
}

func newFakeAdminCatalog() *fakeAdminCatalog {
	return &fakeAdminCatalog{anime: map[int64]*db.AdminGetAnimeRow{}, eps: map[int64]*db.AdminGetEpisodeRow{},
		terms: map[manage.TermKind][]manage.Term{}, links: map[int64]*manage.Links{}, posters: true, framesOn: true, frames: map[int64][]manage.FrameItem{}, pubOK: map[int64]bool{}}
}

func (f *fakeAdminCatalog) audit(a manage.Actor, action string, id int64) {
	f.log = append(f.log, fmt.Sprintf("%s %s %d", a.Name, action, id))
}

func (f *fakeAdminCatalog) ListAnime(_ context.Context, q string, _ int) ([]db.AdminListAnimeRow, int, error) {
	var out []db.AdminListAnimeRow
	for _, a := range f.anime {
		if q == "" || strings.Contains(a.Title, q) {
			out = append(out, db.AdminListAnimeRow{ID: a.ID, Slug: a.Slug, Title: a.Title, Kind: a.Kind, Year: a.Year, Status: a.Status})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, len(out), nil
}
func (f *fakeAdminCatalog) Anime(_ context.Context, id int64) (db.AdminGetAnimeRow, []db.AdminListEpisodesRow, error) {
	a, ok := f.anime[id]
	if !ok {
		return db.AdminGetAnimeRow{}, nil, manage.ErrNotFound
	}
	var eps []db.AdminListEpisodesRow
	for _, e := range f.eps {
		if e.AnimeID == id {
			eps = append(eps, db.AdminListEpisodesRow{ID: e.ID, Number: e.Number, Title: e.Title, Status: e.Status})
		}
	}
	return *a, eps, nil
}
func (f *fakeAdminCatalog) CreateAnime(_ context.Context, a manage.Actor, in manage.AnimeInput) (int64, error) {
	if in.Title == "" {
		return 0, manage.Invalid{"title": "Название: от 1 до 256 символов."}
	}
	for _, x := range f.anime {
		if x.Slug == in.Slug {
			return 0, manage.ErrConflict
		}
	}
	f.n++
	f.anime[f.n] = &db.AdminGetAnimeRow{ID: f.n, Slug: in.Slug, Title: in.Title, Kind: db.AnimeKind(in.Kind), Year: 2020, AgeRating: in.AgeRating,
		ReleaseStatus: db.ReleaseStatus(in.ReleaseStatus), Status: db.ContentStatusDraft}
	f.audit(a, "anime.create", f.n)
	return f.n, nil
}
func (f *fakeAdminCatalog) UpdateAnime(_ context.Context, a manage.Actor, id int64, in manage.AnimeInput) error {
	x, ok := f.anime[id]
	if !ok {
		return manage.ErrNotFound
	}
	if in.Title == "" {
		return manage.Invalid{"title": "Название: от 1 до 256 символов."}
	}
	x.Title = in.Title
	f.audit(a, "anime.update", id)
	return nil
}
func (f *fakeAdminCatalog) SetAnimePublished(_ context.Context, a manage.Actor, id int64, p bool) error {
	if p && f.publishOff {
		return manage.ErrPublishOff
	}
	x, ok := f.anime[id]
	if !ok {
		return manage.ErrNotFound
	}
	st := map[bool]db.ContentStatus{true: db.ContentStatusPublished, false: db.ContentStatusDraft}[p]
	if x.Status == st {
		return manage.ErrNoChange
	}
	x.Status = st
	f.audit(a, map[bool]string{true: "anime.publish", false: "anime.unpublish"}[p], id)
	return nil
}
func (f *fakeAdminCatalog) DeleteAnime(_ context.Context, a manage.Actor, id int64) error {
	if _, ok := f.anime[id]; !ok {
		return manage.ErrNotFound
	}
	delete(f.anime, id)
	f.audit(a, "anime.delete", id)
	return nil
}
func (f *fakeAdminCatalog) Episode(_ context.Context, id int64) (db.AdminGetEpisodeRow, error) {
	e, ok := f.eps[id]
	if !ok {
		return db.AdminGetEpisodeRow{}, manage.ErrNotFound
	}
	return *e, nil
}
func (f *fakeAdminCatalog) CreateEpisode(_ context.Context, a manage.Actor, aid int64, in manage.EpisodeInput) (int64, error) {
	an, ok := f.anime[aid]
	if !ok {
		return 0, manage.ErrNotFound
	}
	if in.Number == "0" {
		return 0, manage.Invalid{"number": "Номер: от 1 до 10000."}
	}
	for _, e := range f.eps {
		if e.AnimeID == aid && fmt.Sprint(e.Number) == in.Number {
			return 0, manage.ErrConflict
		}
	}
	f.n++
	var num int32
	fmt.Sscan(in.Number, &num)
	f.eps[f.n] = &db.AdminGetEpisodeRow{ID: f.n, AnimeID: aid, Number: num, Title: in.Title, Status: db.ContentStatusDraft, AnimeTitle: an.Title}
	f.audit(a, "episode.create", f.n)
	return f.n, nil
}
func (f *fakeAdminCatalog) UpdateEpisode(_ context.Context, a manage.Actor, id int64, in manage.EpisodeInput) error {
	e, ok := f.eps[id]
	if !ok {
		return manage.ErrNotFound
	}
	e.Title = in.Title
	f.audit(a, "episode.update", id)
	return nil
}
func (f *fakeAdminCatalog) SetEpisodePublished(_ context.Context, a manage.Actor, id int64, p bool) error {
	e, ok := f.eps[id]
	if !ok {
		return manage.ErrNotFound
	}
	if p && f.publishOff {
		return manage.ErrPublishOff
	}
	if p && f.noRights {
		return manage.ErrNoRights
	}
	e.Status = map[bool]db.ContentStatus{true: db.ContentStatusPublished, false: db.ContentStatusDraft}[p]
	f.audit(a, map[bool]string{true: "episode.publish", false: "episode.unpublish"}[p], id)
	return nil
}
func (f *fakeAdminCatalog) DeleteEpisode(_ context.Context, a manage.Actor, id int64) (int64, error) {
	e, ok := f.eps[id]
	if !ok {
		return 0, manage.ErrNotFound
	}
	delete(f.eps, id)
	f.audit(a, "episode.delete", id)
	return e.AnimeID, nil
}
func (f *fakeAdminCatalog) Audit(context.Context, int64) ([]manage.AuditEntry, error) {
	var out []manage.AuditEntry
	for i := len(f.log) - 1; i >= 0; i-- {
		p := strings.Fields(f.log[i])
		out = append(out, manage.AuditEntry{ListAdminAuditRow: db.ListAdminAuditRow{ID: int64(i + 1), Actor: p[0], Action: p[1], ObjectType: "anime",
			ObjectID: pgtype.Int8{Int64: 1, Valid: true}, Ip: "192.0.2.1"}, Details: `{"slug":"<x>"}`})
	}
	return out, nil
}
func (f *fakeAdminCatalog) LogAuth(_ context.Context, a manage.Actor, action string, _ map[string]any) error {
	f.audit(a, action, a.ID)
	return nil
}

// adminIn — клиент с повышенной сессией (пароль + TOTP).
func adminIn(t *testing.T) (*adminClient, *fakeAdmin, *fakeAdminCatalog) {
	c, fa := newAdminClient(t, true)
	fa.hasTOTP = true
	c.login("owner", "correct horse battery", nil)
	v := c.do(httptest.NewRequest(http.MethodGet, "/admin/totp", nil))
	if r := c.post("/admin/totp", url.Values{"_csrf": {csrfFrom(t, v.Body.String())}, "code": {"123456"}}, nil); r.Code != http.StatusSeeOther {
		t.Fatalf("второй фактор: %d", r.Code)
	}
	return c, fa, c.catalog()
}

func (c *adminClient) catalog() *fakeAdminCatalog { return c.cat }

func (c *adminClient) get(path string) *httptest.ResponseRecorder {
	return c.do(httptest.NewRequest(http.MethodGet, path, nil))
}

func TestAdminCatalogRequiresMFA(t *testing.T) {
	c, _ := newAdminClient(t, true)
	for _, p := range []string{"/admin", "/admin/anime/new", "/admin/anime/1", "/admin/episodes/1", "/admin/audit"} {
		if r := c.get(p); r.Code != http.StatusSeeOther || r.Header().Get("Location") != "/login" {
			t.Errorf("%s без сессии: %d %s", p, r.Code, r.Header().Get("Location"))
		}
	}
	// Пароль без TOTP: в админку нельзя, POST тоже.
	c.login("owner", "correct horse battery", nil)
	g := c.get("/admin/totp/setup")
	tok := csrfFrom(t, g.Body.String())
	if r := c.post("/admin/anime", url.Values{"_csrf": {tok}, "slug": {"x"}, "title": {"X"}}, nil); r.Code != http.StatusSeeOther || r.Header().Get("Location") != "/admin/totp/setup" {
		t.Fatalf("POST без второго фактора: %d %s", r.Code, r.Header().Get("Location"))
	}
	if n := len(c.cat.anime); n != 0 {
		t.Fatal("создано без второго фактора")
	}
}

func TestAdminCatalogFlow(t *testing.T) {
	c, _, cat := adminIn(t)
	home := c.get("/admin")
	b := home.Body.String()
	if home.Code != 200 || !strings.Contains(b, `content="noindex, nofollow"`) || home.Header().Get("X-Robots-Tag") == "" || home.Header().Get("Cache-Control") != "no-store" ||
		!strings.Contains(b, "owner") || !strings.Contains(b, `href="/admin/anime/new"`) {
		t.Fatalf("/admin: %d\n%s", home.Code, b)
	}
	tok := csrfFrom(t, b)
	form := url.Values{"_csrf": {tok}, "slug": {"test-anime"}, "title": {"Тест"}, "kind": {"tv"}, "year": {"2020"}, "age_rating": {"18+"}, "release_status": {"completed"}}
	// Без CSRF и с чужим Origin — 403, ничего не создано.
	noCSRF := url.Values{}
	for k, v := range form {
		if k != "_csrf" {
			noCSRF[k] = v
		}
	}
	if r := c.post("/admin/anime", noCSRF, nil); r.Code != http.StatusForbidden {
		t.Fatalf("без CSRF: %d", r.Code)
	}
	if r := c.post("/admin/anime", form, map[string]string{"Origin": "https://evil.example"}); r.Code != http.StatusForbidden {
		t.Fatalf("чужой Origin: %d", r.Code)
	}
	if len(cat.anime) != 0 {
		t.Fatal("создано при отказе")
	}
	// Ошибка поля — 422 с введёнными значениями.
	bad := url.Values{}
	for k, v := range form {
		bad[k] = v
	}
	bad.Set("title", "")
	if r := c.post("/admin/anime", bad, nil); r.Code != http.StatusUnprocessableEntity || !strings.Contains(r.Body.String(), `value="test-anime"`) || !strings.Contains(r.Body.String(), "field-error") {
		t.Fatalf("валидация: %d", r.Code)
	}
	r := c.post("/admin/anime", form, nil)
	if r.Code != http.StatusSeeOther || r.Header().Get("Location") != "/admin/anime/1?ok=created" {
		t.Fatalf("создание: %d %s", r.Code, r.Header().Get("Location"))
	}
	if r := c.post("/admin/anime", form, nil); r.Code != http.StatusConflict {
		t.Fatalf("повтор слага: %d", r.Code)
	}
	p := c.get("/admin/anime/1?ok=created")
	if p.Code != 200 || !strings.Contains(p.Body.String(), "Создано.") || !strings.Contains(p.Body.String(), "черновик") {
		t.Fatalf("карточка: %d", p.Code)
	}
	// Сообщение — только из словаря.
	if p := c.get("/admin/anime/1?ok=%3Cscript%3E"); strings.Contains(p.Body.String(), "<script>") {
		t.Fatal("текст из запроса попал на страницу")
	}
	for _, path := range []string{"/admin/anime/abc", "/admin/anime/0", "/admin/anime/01", "/admin/anime/99", "/admin/episodes/99"} {
		if r := c.get(path); r.Code != http.StatusNotFound {
			t.Errorf("%s: %d", path, r.Code)
		}
	}
	// Правка.
	form.Set("title", "Тест 2")
	if r := c.post("/admin/anime/1", form, nil); r.Code != http.StatusSeeOther || cat.anime[1].Title != "Тест 2" {
		t.Fatalf("правка: %d", r.Code)
	}
	// Публикация — без кода; снятие — только с верным кодом.
	if r := c.post("/admin/anime/1/publish", url.Values{"_csrf": {tok}}, nil); r.Code != http.StatusSeeOther || cat.anime[1].Status != db.ContentStatusPublished {
		t.Fatalf("публикация: %d", r.Code)
	}
	if r := c.post("/admin/anime/1/publish", url.Values{"_csrf": {tok}}, nil); r.Header().Get("Location") != "/admin/anime/1?e=nochange" {
		t.Fatalf("повторная публикация: %s", r.Header().Get("Location"))
	}
	pub := c.get("/admin/anime/1").Body.String()
	if !strings.Contains(pub, `action="/admin/anime/1/unpublish"`) || !strings.Contains(pub, `href="/anime/test-anime"`) {
		t.Fatal("нет формы снятия с кодом")
	}
	for _, code := range []string{"", "111111"} {
		r := c.post("/admin/anime/1/unpublish", url.Values{"_csrf": {tok}, "code": {code}}, nil)
		if r.Header().Get("Location") != "/admin/anime/1?e=code" || cat.anime[1].Status != db.ContentStatusPublished {
			t.Fatalf("снятие без верного кода %q: %d %s", code, r.Code, r.Header().Get("Location"))
		}
	}
	if !strings.Contains(c.get("/admin/anime/1?e=code").Body.String(), codeFailMsg) {
		t.Fatal("нет сообщения о неверном коде")
	}
	if r := c.post("/admin/anime/1/unpublish", url.Values{"_csrf": {tok}, "code": {"654321"}}, nil); r.Code != http.StatusSeeOther || cat.anime[1].Status != db.ContentStatusDraft {
		t.Fatalf("снятие: %d", r.Code)
	}
	// Эпизоды.
	if r := c.post("/admin/anime/1/episodes", url.Values{"_csrf": {tok}, "number": {"0"}}, nil); r.Code != http.StatusUnprocessableEntity {
		t.Fatalf("эпизод 0: %d", r.Code)
	}
	if r := c.post("/admin/anime/1/episodes", url.Values{"_csrf": {tok}, "number": {"1"}, "title": {"Первый"}}, nil); r.Code != http.StatusSeeOther {
		t.Fatalf("эпизод: %d", r.Code)
	}
	if r := c.post("/admin/anime/1/episodes", url.Values{"_csrf": {tok}, "number": {"1"}}, nil); r.Code != http.StatusConflict {
		t.Fatalf("дубль номера: %d", r.Code)
	}
	if r := c.post("/admin/anime/99/episodes", url.Values{"_csrf": {tok}, "number": {"1"}}, nil); r.Code != http.StatusNotFound {
		t.Fatalf("эпизод к несуществующему: %d", r.Code)
	}
	var eid int64
	for id := range cat.eps {
		eid = id
	}
	ep := c.get(fmt.Sprintf("/admin/episodes/%d", eid))
	if ep.Code != 200 || !strings.Contains(ep.Body.String(), "Тест 2") {
		t.Fatalf("эпизод: %d", ep.Code)
	}
	if r := c.post(fmt.Sprintf("/admin/episodes/%d/publish", eid), url.Values{"_csrf": {tok}}, nil); r.Code != http.StatusSeeOther || cat.eps[eid].Status != db.ContentStatusPublished {
		t.Fatalf("публикация эпизода: %d", r.Code)
	}
	if r := c.post(fmt.Sprintf("/admin/episodes/%d/delete", eid), url.Values{"_csrf": {tok}, "code": {"1"}}, nil); cat.eps[eid] == nil || r.Code != http.StatusSeeOther {
		t.Fatal("эпизод удалён без кода")
	}
	if r := c.post(fmt.Sprintf("/admin/episodes/%d/delete", eid), url.Values{"_csrf": {tok}, "code": {"654321"}}, nil); cat.eps[eid] != nil || r.Header().Get("Location") != "/admin/anime/1?ok=deleted" {
		t.Fatalf("удаление эпизода: %s", r.Header().Get("Location"))
	}
	// Удаление тайтла — только с кодом.
	if r := c.post("/admin/anime/1/delete", url.Values{"_csrf": {tok}}, nil); cat.anime[1] == nil || r.Code != http.StatusSeeOther {
		t.Fatal("тайтл удалён без кода")
	}
	if r := c.post("/admin/anime/1/delete", url.Values{"_csrf": {tok}, "code": {"654321"}}, nil); cat.anime[1] != nil || r.Header().Get("Location") != "/admin?ok=deleted" {
		t.Fatal("удаление тайтла")
	}
	// Журнал: все действия от имени owner, вход и второй фактор тоже.
	want := []string{"auth.login", "auth.mfa", "anime.create", "anime.update", "anime.publish", "anime.unpublish", "episode.create", "episode.publish", "episode.delete", "anime.delete"}
	got := strings.Join(cat.log, "\n")
	for _, w := range want {
		if !strings.Contains(got, "owner "+w+" ") {
			t.Errorf("в журнале нет %s:\n%s", w, got)
		}
	}
	au := c.get("/admin/audit")
	if au.Code != 200 || !strings.Contains(au.Body.String(), "anime.delete") || !strings.Contains(au.Body.String(), "&lt;x&gt;") || au.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("журнал: %d\n%s", au.Code, au.Body.String())
	}
}

func TestAdminReauthThrottleLogsOut(t *testing.T) {
	c, _, cat := adminIn(t)
	tok := csrfFrom(t, c.get("/admin").Body.String())
	form := url.Values{"_csrf": {tok}, "slug": {"x"}, "title": {"X"}, "kind": {"tv"}, "year": {"2020"}, "age_rating": {"18+"}, "release_status": {"completed"}}
	c.post("/admin/anime", form, nil)
	r := c.post("/admin/anime/1/delete", url.Values{"_csrf": {tok}, "code": {"000000"}}, nil)
	if r.Code != http.StatusTooManyRequests || c.cookies[adminCookieSecure] != nil || cat.anime[1] == nil {
		t.Fatalf("лимит повторной проверки: %d", r.Code)
	}
	if r := c.get("/admin"); r.Header().Get("Location") != "/login" {
		t.Fatal("после лимита сессия жива")
	}
}
