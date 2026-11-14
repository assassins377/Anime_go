package server

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"goanime/internal/article"
	"goanime/internal/db"
	"goanime/internal/flags"
	"goanime/internal/manage"
	"goanime/web/view"
)

var articlesOnFlags = flags.File{CurrentLevel: "L1", Flags: map[string]flags.Flag{
	"articles": {Level: "L4", Default: true, Exception: "docs/adr/0035-articles-flag-exception.md", ExceptionUntil: "2027-02-11"},
	"auth_ui":  {Level: "L2", Default: true},
}}

type fakeArticles struct {
	mu       sync.Mutex
	pages    map[string]view.ArticlePage
	list     view.ArticleList
	comments int
	likes    map[int64]bool
	books    map[int64]bool
	throttle int
}

func newFakeArticles() *fakeArticles {
	return &fakeArticles{
		pages: map[string]view.ArticlePage{
			"hello": {ID: 1, Slug: "hello", Title: "Привет", Lead: "Анонс", BodyHTML: article.RenderMarkdown("Текст статьи **жирный**.\n\n<script>alert(1)</script>\n\n[x](javascript:alert(1))"), Date: "1 января 2026", DateISO: "2026-01-01"},
		},
		list:  view.ArticleList{Items: []view.ArticleItem{{Slug: "hello", Title: "Привет", Lead: "Анонс", Date: "1 января 2026"}}, Total: 1, Page: 1},
		likes: map[int64]bool{}, books: map[int64]bool{},
	}
}

func (f *fakeArticles) List(_ context.Context, flt article.ListFilter) (view.ArticleList, error) {
	if flt.Page > article.MaxPage || flt.Year < 0 || flt.Year > 2100 {
		return view.ArticleList{}, article.ErrInvalid
	}
	return f.list, nil
}

func (f *fakeArticles) Get(_ context.Context, slug string, userID int64) (view.ArticlePage, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	p, ok := f.pages[slug]
	if !ok {
		return view.ArticlePage{}, article.ErrNotFound
	}
	p.Liked, p.Bookmarked = f.likes[userID], f.books[userID]
	if f.likes[userID] {
		p.Likes = 1
	}
	return p, nil
}

func (f *fakeArticles) AddComment(_ context.Context, slug string, userID int64, _, body string, _ int64) (int64, error) {
	if _, err := f.Get(context.Background(), slug, userID); err != nil {
		return 0, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.comments++
	if f.throttle > 0 && f.comments > f.throttle {
		return 0, article.ErrThrottled
	}
	if v, err := commentCheck(body); err != nil {
		return 0, v
	}
	return int64(f.comments), nil
}

func commentCheck(body string) (article.Invalid, error) {
	s := strings.TrimSpace(body)
	if len([]rune(s)) < article.CommentMin || len([]rune(s)) > article.CommentMax {
		return article.Invalid{"body": "Проверьте текст комментария."}, article.Invalid{"body": "Проверьте текст комментария."}
	}
	return nil, nil
}

func (f *fakeArticles) EditComment(_ context.Context, slug string, _, _ int64, body string) error {
	if _, err := f.Get(context.Background(), slug, 1); err != nil {
		return err
	}
	if _, err := commentCheck(body); err != nil {
		return err
	}
	return nil
}

func (f *fakeArticles) DeleteOwnComment(_ context.Context, slug string, _, _ int64) error {
	if _, err := f.Get(context.Background(), slug, 1); err != nil {
		return err
	}
	return nil
}

func (f *fakeArticles) ReportComment(_ context.Context, slug string, _, _ int64, _, _ string) error {
	if _, err := f.Get(context.Background(), slug, 1); err != nil {
		return err
	}
	return nil
}

func (f *fakeArticles) ToggleLike(_ context.Context, slug string, userID int64) error {
	if _, err := f.Get(context.Background(), slug, userID); err != nil {
		return err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.likes[userID] = !f.likes[userID]
	return nil
}

func (f *fakeArticles) ToggleBookmark(_ context.Context, slug string, userID int64) error {
	if _, err := f.Get(context.Background(), slug, userID); err != nil {
		return err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.books[userID] = !f.books[userID]
	return nil
}

func (f *fakeArticles) Bookmarks(_ context.Context, userID int64) ([]view.ArticleItem, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if !f.books[userID] {
		return nil, nil
	}
	return []view.ArticleItem{{Slug: "hello", Title: "Привет"}}, nil
}

type fakeAdminArticles struct {
	listFilter            string
	listBefore, listAfter int64
	comments              []db.AdminListArticleCommentsRow
}

func newFakeAdminArticles() *fakeAdminArticles { return &fakeAdminArticles{} }

func (f *fakeAdminArticles) articleRow() db.AdminGetArticleRow {
	return db.AdminGetArticleRow{ID: 1, Slug: "hello", Title: "Привет", Lead: "Анонс", Body: "Текст статьи достаточно длинный.", Status: "draft",
		CreatedAt: pgtype.Timestamptz{Time: time.Now(), Valid: true}, UpdatedAt: pgtype.Timestamptz{Time: time.Now(), Valid: true}}
}

func (f *fakeAdminArticles) ListArticles(context.Context, string, string, int) ([]db.AdminListArticlesRow, int, error) {
	return []db.AdminListArticlesRow{{ID: 1, Slug: "hello", Title: "Привет", Status: "draft"}}, 1, nil
}
func (f *fakeAdminArticles) Article(_ context.Context, id int64) (db.AdminGetArticleRow, error) {
	if id != 1 {
		return db.AdminGetArticleRow{}, manage.ErrNotFound
	}
	return f.articleRow(), nil
}
func (f *fakeAdminArticles) PublishedAnimeOptions(context.Context) ([]db.ListPublishedAnimeOptionsRow, error) {
	return []db.ListPublishedAnimeOptionsRow{{ID: 1, Slug: "lantern", Title: "Фонарь"}}, nil
}
func (f *fakeAdminArticles) CreateArticle(context.Context, manage.Actor, manage.ArticleInput) (int64, error) {
	return 1, nil
}
func (f *fakeAdminArticles) SaveArticle(context.Context, manage.Actor, int64, manage.ArticleInput) error {
	return nil
}
func (f *fakeAdminArticles) PublishArticle(context.Context, manage.Actor, int64, time.Time) error {
	return nil
}
func (f *fakeAdminArticles) ArchiveArticle(context.Context, manage.Actor, int64) error { return nil }
func (f *fakeAdminArticles) DraftArticle(context.Context, manage.Actor, int64) error   { return nil }
func (f *fakeAdminArticles) ArticleRevisions(context.Context, int64) ([]db.ListArticleRevisionsRow, error) {
	return []db.ListArticleRevisionsRow{{ID: 2, Action: "create", Title: "Привет", Actor: "admin", CreatedAt: pgtype.Timestamptz{Time: time.Now(), Valid: true}}}, nil
}
func (f *fakeAdminArticles) ArticleRevision(_ context.Context, articleID, revID int64) (db.GetArticleRevisionRow, error) {
	if articleID != 1 || revID != 2 {
		return db.GetArticleRevisionRow{}, manage.ErrNotFound
	}
	return db.GetArticleRevisionRow{ID: 2, ArticleID: 1, Action: "create", Slug: "hello", Title: "Привет", Body: "Текст статьи достаточно длинный.", Status: "draft", Actor: "admin", CreatedAt: pgtype.Timestamptz{Time: time.Now(), Valid: true}}, nil
}
func (f *fakeAdminArticles) RestoreArticleRevision(context.Context, manage.Actor, int64, int64) error {
	return nil
}
func (f *fakeAdminArticles) ListArticleComments(_ context.Context, filter string, before, after int64) ([]db.AdminListArticleCommentsRow, error) {
	f.listFilter, f.listBefore, f.listAfter = filter, before, after
	return f.comments, nil
}
func (f *fakeAdminArticles) HideArticleComment(context.Context, manage.Actor, int64) error {
	return nil
}
func (f *fakeAdminArticles) UnhideArticleComment(context.Context, manage.Actor, int64) error {
	return nil
}
func (f *fakeAdminArticles) DeleteArticleComment(context.Context, manage.Actor, int64) error {
	return nil
}

func articlesClient(t *testing.T, on bool) (*adminClient, *fakeViewers, *fakeArticles) {
	t.Helper()
	fa := newFakeArticles()
	c, fv := viewerClient(t, func(d *Deps) {
		if on {
			d.Flags = articlesOnFlags
		}
		d.Articles = fa
		d.AdminArticles = newFakeAdminArticles()
	})
	return c, fv, fa
}

func TestArticlesFlagOffNoRoutes(t *testing.T) {
	c, fv, _ := articlesClient(t, false)
	fv.add("a@example.com", "correct horse battery")
	c.viewerLogin("a@example.com", "correct horse battery", "")
	for _, p := range []string{"/articles", "/articles/hello", "/account/bookmarks", "/admin/articles"} {
		if r := c.get(p); r.Code != http.StatusNotFound {
			t.Errorf("флаг выключен: GET %s → %d", p, r.Code)
		}
	}
}

func TestArticlesGuestRedirect(t *testing.T) {
	c, _, _ := articlesClient(t, true)
	for _, p := range []string{"/articles", "/articles/hello", "/articles/draft-one", "/account/bookmarks"} {
		r := c.get(p)
		if r.Code != http.StatusSeeOther || !strings.Contains(r.Header().Get("Location"), "/account/login?") {
			t.Errorf("гость %s: %d %s", p, r.Code, r.Header().Get("Location"))
		}
		if !strings.Contains(r.Header().Get("Location"), "next=") {
			t.Errorf("гость %s: нет next", p)
		}
	}
}

func TestArticlesUnconfirmedRedirect(t *testing.T) {
	c, fv, _ := articlesClient(t, true)
	fv.add("u@example.com", "correct horse battery")
	fv.unconf["u@example.com"] = true
	fv.sessions["unconf-token-aaaaaaaaaaaaaaaaaaaa"] = "u@example.com"
	c.cookies[viewerCookieSecure] = &http.Cookie{Name: viewerCookieSecure, Value: "unconf-token-aaaaaaaaaaaaaaaaaaaa", Path: "/"}
	for _, p := range []string{"/articles", "/articles/hello", "/account/bookmarks"} {
		r := c.get(p)
		if r.Code != http.StatusSeeOther || r.Header().Get("Location") != "/account" {
			t.Errorf("неподтверждённый %s: %d %s", p, r.Code, r.Header().Get("Location"))
		}
	}
}

func TestArticlesConfirmedReadAndHidden(t *testing.T) {
	c, fv, _ := articlesClient(t, true)
	fv.add("a@example.com", "correct horse battery")
	c.viewerLogin("a@example.com", "correct horse battery", "")
	list := c.get("/articles")
	if list.Code != http.StatusOK || !strings.Contains(list.Body.String(), "Привет") || !strings.Contains(list.Body.String(), `content="noindex, nofollow"`) {
		t.Fatalf("список: %d", list.Code)
	}
	if list.Header().Get("Cache-Control") != "no-store" {
		t.Errorf("список Cache-Control=%q", list.Header().Get("Cache-Control"))
	}
	p := c.get("/articles/hello")
	b := p.Body.String()
	if p.Code != http.StatusOK || !strings.Contains(b, "Привет") || !strings.Contains(b, "<strong>жирный</strong>") {
		t.Fatalf("статья: %d", p.Code)
	}
	for _, bad := range []string{"<script>", "javascript:", "alert(1)"} {
		if strings.Contains(b, bad) {
			t.Errorf("в HTML остался XSS-фрагмент %q", bad)
		}
	}
	if !strings.Contains(b, `content="noindex, nofollow"`) {
		t.Error("у статьи нет noindex")
	}
	for _, slug := range []string{"draft-one", "soon", "old", "no-such"} {
		if r := c.get("/articles/" + slug); r.Code != http.StatusNotFound {
			t.Errorf("%s: %d, ждали 404", slug, r.Code)
		}
	}
}

func TestArticlesCSRFAndActions(t *testing.T) {
	c, fv, fa := articlesClient(t, true)
	fv.add("a@example.com", "correct horse battery")
	c.viewerLogin("a@example.com", "correct horse battery", "")
	page := c.get("/articles/hello")
	tok := csrfFrom(t, page.Body.String())
	if r := c.post("/articles/hello/like", url.Values{"_csrf": {"bad"}}, nil); r.Code != http.StatusForbidden {
		t.Fatalf("без верного CSRF: %d", r.Code)
	}
	if r := c.post("/articles/hello/like", url.Values{"_csrf": {tok}}, nil); r.Code != http.StatusSeeOther {
		t.Fatalf("лайк: %d", r.Code)
	}
	if r := c.post("/articles/hello/bookmark", url.Values{"_csrf": {tok}}, nil); r.Code != http.StatusSeeOther {
		t.Fatalf("закладка: %d", r.Code)
	}
	if r := c.post("/articles/hello/comments", url.Values{"_csrf": {tok}, "body": {"x"}}, nil); r.Code != http.StatusUnprocessableEntity {
		t.Fatalf("короткий комментарий: %d", r.Code)
	}
	if r := c.post("/articles/hello/comments", url.Values{"_csrf": {tok}, "body": {"<b>hello</b> и текст"}}, nil); r.Code != http.StatusSeeOther {
		t.Fatalf("комментарий: %d %s", r.Code, r.Body.String())
	}
	bm := c.get("/account/bookmarks")
	if bm.Code != http.StatusOK || !strings.Contains(bm.Body.String(), "Привет") {
		t.Fatalf("закладки: %d", bm.Code)
	}
	fa.throttle = 1
	fa.comments = 1
	if r := c.post("/articles/hello/comments", url.Values{"_csrf": {tok}, "body": {"ещё один комментарий"}}, nil); r.Code != http.StatusTooManyRequests {
		t.Fatalf("лимит: %d", r.Code)
	}
}

func TestArticlesNotInSitemap(t *testing.T) {
	c, _, _ := articlesClient(t, true)
	r := c.get("/sitemap.xml")
	if r.Code != http.StatusOK {
		t.Fatalf("sitemap: %d", r.Code)
	}
	if strings.Contains(r.Body.String(), "/articles") {
		t.Fatal("статьи попали в sitemap")
	}
}

func TestArticlesAdminOnlyWrite(t *testing.T) {
	c, fv, _ := articlesClient(t, true)
	fv.add("a@example.com", "correct horse battery")
	c.viewerLogin("a@example.com", "correct horse battery", "")
	r := c.get("/admin/articles")
	if r.Code == http.StatusOK || strings.Contains(r.Body.String(), "Новая статья") {
		t.Fatalf("зритель открыл админку статей: %d", r.Code)
	}
}

func TestArticlesListBadQuery(t *testing.T) {
	c, fv, _ := articlesClient(t, true)
	fv.add("a@example.com", "correct horse battery")
	c.viewerLogin("a@example.com", "correct horse battery", "")
	for _, p := range []string{"/articles?year=nope", "/articles?page=nope", "/articles?page=501"} {
		if r := c.get(p); r.Code != http.StatusBadRequest {
			t.Errorf("%s: %d", p, r.Code)
		}
	}
}
