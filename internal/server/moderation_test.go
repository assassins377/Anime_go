package server

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"goanime/internal/auth"
	"goanime/internal/db"
	"goanime/internal/manage"
)

func TestModerationAuthzAndCSRF(t *testing.T) {
	c, fa := newAdminClientWith(t, false, fullAdminDeps)
	fa.hasTOTP = true

	// Гость без сессии — не видит очереди.
	if r := c.do(httptest.NewRequest(http.MethodGet, "/admin/reports", nil)); r.Code == http.StatusOK {
		t.Fatalf("гость увидел очередь жалоб: %d", r.Code)
	}

	fa.role = auth.RoleModerator
	c.cookies["hp_admin"] = &http.Cookie{Name: "hp_admin", Value: fa.newTok(true)}
	for _, path := range []string{"/admin/reports", "/admin/sanctions", "/admin/appeals", "/admin/episode-comments", "/admin/article-comments"} {
		r := c.do(httptest.NewRequest(http.MethodGet, path, nil))
		if r.Code != http.StatusOK {
			body := r.Body.String()
			if len(body) > 240 {
				body = body[:240]
			}
			t.Errorf("модератор %s: %d %s", path, r.Code, body)
		}
	}
	for _, path := range []string{"/admin/articles", "/admin/viewers", "/admin/staff"} {
		r := c.do(httptest.NewRequest(http.MethodGet, path, nil))
		if r.Code != http.StatusForbidden {
			t.Errorf("модератор не должен видеть %s: %d", path, r.Code)
		}
	}

	if r := c.post("/admin/reports/1/resolve", url.Values{"note": {"ok"}}, nil); r.Code != http.StatusForbidden {
		t.Errorf("без CSRF resolve: %d", r.Code)
	}

	fa.role = auth.RoleAdmin
	c.cookies["hp_admin"] = &http.Cookie{Name: "hp_admin", Value: fa.newTok(true)}
	g := c.do(httptest.NewRequest(http.MethodGet, "/admin/staff", nil))
	if g.Code != http.StatusOK {
		t.Fatalf("admin staff: %d", g.Code)
	}
	if r := c.post("/admin/staff/2/disable", url.Values{}, nil); r.Code != http.StatusForbidden {
		t.Errorf("disable без CSRF: %d", r.Code)
	}
	csrf := csrfFrom(t, g.Body.String())
	if r := c.post("/admin/staff/2/disable", url.Values{"_csrf": {csrf}}, nil); r.Header().Get("Location") != "/admin/staff?e=code" {
		// без кода — редирект за повторным кодом
		if r.Code == http.StatusOK {
			t.Errorf("disable без TOTP принят: %d", r.Code)
		}
	}
}

func TestModerationQueuePaging(t *testing.T) {
	fm := &fakeModerator{}
	arts := newFakeAdminArticles()
	c, fa := newAdminClientWith(t, false, func(d *Deps) {
		fullAdminDeps(d)
		d.Moderation = fm
		d.AdminArticles = arts
	})
	fa.role = auth.RoleModerator
	c.cookies["hp_admin"] = &http.Cookie{Name: "hp_admin", Value: fa.newTok(true)}

	paths := []string{"/admin/reports", "/admin/sanctions", "/admin/appeals", "/admin/episode-comments", "/admin/article-comments"}
	for _, path := range paths {
		for _, q := range []string{"before=-1", "before=abc", "before=0", "after=xyz", "after=0", "before=2&after=3"} {
			r := c.do(httptest.NewRequest(http.MethodGet, path+"?"+q, nil))
			if r.Code != http.StatusBadRequest {
				t.Errorf("%s?%s: %d, хотели 400", path, q, r.Code)
			}
		}
	}

	// Полная страница — «Дальше» сохраняет фильтр; неверные курсоры уже отклонены.
	fm.reports = queueReportRows(manage.PageSize, 100)
	r := c.do(httptest.NewRequest(http.MethodGet, "/admin/reports?status=resolved", nil))
	if r.Code != http.StatusOK {
		t.Fatalf("reports: %d", r.Code)
	}
	if fm.listFilter != "resolved" || fm.listBefore != 0 || fm.listAfter != 0 {
		t.Errorf("reports cursor: filter=%q before=%d after=%d", fm.listFilter, fm.listBefore, fm.listAfter)
	}
	body := r.Body.String()
	if !strings.Contains(body, "/admin/reports?before=51&amp;status=resolved") && !strings.Contains(body, "/admin/reports?before=51&status=resolved") {
		t.Errorf("reports: нет «Дальше» с фильтром:\n%s", clip(body))
	}
	if strings.Contains(body, "rel=\"prev\"") {
		t.Error("reports: на первой странице не должно быть «Назад»")
	}

	r = c.do(httptest.NewRequest(http.MethodGet, "/admin/reports?status=resolved&before=51", nil))
	if r.Code != http.StatusOK {
		t.Fatalf("reports before: %d", r.Code)
	}
	if fm.listBefore != 51 || fm.listAfter != 0 {
		t.Errorf("reports before cursor: %d %d", fm.listBefore, fm.listAfter)
	}
	body = r.Body.String()
	if !strings.Contains(body, "after=100") || !strings.Contains(body, "rel=\"prev\"") {
		t.Errorf("reports: нет «Назад» after=100:\n%s", clip(body))
	}

	r = c.do(httptest.NewRequest(http.MethodGet, "/admin/reports?status=all", nil))
	if r.Code != http.StatusOK {
		t.Fatalf("reports all: %d", r.Code)
	}
	if fm.listFilter != "" {
		t.Errorf("status=all должен уходить как пустой фильтр: %q", fm.listFilter)
	}
	if !strings.Contains(r.Body.String(), "status=all") {
		t.Errorf("reports all: ссылка «Дальше» должна сохранять status=all:\n%s", clip(r.Body.String()))
	}

	fm.sanctions = queueSanctionRows(manage.PageSize, 80)
	r = c.do(httptest.NewRequest(http.MethodGet, "/admin/sanctions?active=0&viewer=9", nil))
	if r.Code != http.StatusOK {
		t.Fatalf("sanctions: %d", r.Code)
	}
	if fm.sanctionsViewer != 9 || fm.sanctionsActive || fm.listBefore != 0 {
		t.Errorf("sanctions filters: viewer=%d active=%v before=%d", fm.sanctionsViewer, fm.sanctionsActive, fm.listBefore)
	}
	body = r.Body.String()
	if !strings.Contains(body, "before=31") || !strings.Contains(body, "active=0") || !strings.Contains(body, "viewer=9") {
		t.Errorf("sanctions: нет «Дальше» с фильтрами:\n%s", clip(body))
	}

	fm.appeals = queueAppealRows(3, 10)
	r = c.do(httptest.NewRequest(http.MethodGet, "/admin/appeals?status=approved", nil))
	if r.Code != http.StatusOK {
		t.Fatalf("appeals: %d", r.Code)
	}
	if fm.listFilter != "approved" {
		t.Errorf("appeals filter: %q", fm.listFilter)
	}
	if strings.Contains(r.Body.String(), "rel=\"next\"") {
		t.Error("appeals: неполная страница не должна иметь «Дальше»")
	}

	fm.episodeComments = queueEpisodeCommentRows(manage.PageSize, 100)
	r = c.do(httptest.NewRequest(http.MethodGet, "/admin/episode-comments?filter=hidden", nil))
	if r.Code != http.StatusOK {
		t.Fatalf("episode-comments: %d", r.Code)
	}
	if fm.listFilter != "hidden" {
		t.Errorf("episode filter: %q", fm.listFilter)
	}
	if !strings.Contains(r.Body.String(), "filter=hidden") || !strings.Contains(r.Body.String(), "before=51") {
		t.Errorf("episode-comments: нет «Дальше» с фильтром:\n%s", clip(r.Body.String()))
	}

	arts.comments = queueArticleCommentRows(manage.PageSize, 60)
	r = c.do(httptest.NewRequest(http.MethodGet, "/admin/article-comments?filter=reported", nil))
	if r.Code != http.StatusOK {
		t.Fatalf("article-comments: %d", r.Code)
	}
	if arts.listFilter != "reported" {
		t.Errorf("article filter: %q", arts.listFilter)
	}
	body = r.Body.String()
	if !strings.Contains(body, "filter=reported") || !strings.Contains(body, "before=11") {
		t.Errorf("article-comments: нет «Дальше» с фильтром:\n%s", clip(body))
	}

	r = c.do(httptest.NewRequest(http.MethodGet, "/admin/article-comments?filter=reported&after=11", nil))
	if r.Code != http.StatusOK {
		t.Fatalf("article-comments after: %d", r.Code)
	}
	if arts.listAfter != 11 || arts.listBefore != 0 {
		t.Errorf("article after cursor: before=%d after=%d", arts.listBefore, arts.listAfter)
	}
	body = r.Body.String()
	if !strings.Contains(body, "rel=\"prev\"") || !strings.Contains(body, "after=60") {
		t.Errorf("article-comments: нет «Назад» after=60:\n%s", clip(body))
	}
	if !strings.Contains(body, "before=11") || !strings.Contains(body, "rel=\"next\"") {
		t.Errorf("article-comments: нет «Дальше» после after:\n%s", clip(body))
	}
}

func queueReportRows(n int, first int64) []db.ListCommentReportsRow {
	out := make([]db.ListCommentReportsRow, n)
	for i := 0; i < n; i++ {
		out[i] = db.ListCommentReportsRow{ID: first - int64(i), TargetKind: "episode_comment", Reason: "spam", Status: "open"}
	}
	return out
}

func queueSanctionRows(n int, first int64) []db.ListViewerSanctionsRow {
	out := make([]db.ListViewerSanctionsRow, n)
	for i := 0; i < n; i++ {
		out[i] = db.ListViewerSanctionsRow{ID: first - int64(i), ViewerID: 2, Nickname: "viewer", Kind: "comments", Reason: "спам"}
	}
	return out
}

func queueAppealRows(n int, first int64) []db.ListSanctionAppealsRow {
	out := make([]db.ListSanctionAppealsRow, n)
	for i := 0; i < n; i++ {
		out[i] = db.ListSanctionAppealsRow{ID: first - int64(i), SanctionID: first - int64(i), ViewerID: 2, Nickname: "viewer", Body: "прошу снять", Status: "open", Kind: "comments", SanctionReason: "спам"}
	}
	return out
}

func queueEpisodeCommentRows(n int, first int64) []db.AdminListEpisodeCommentsRow {
	out := make([]db.AdminListEpisodeCommentsRow, n)
	for i := 0; i < n; i++ {
		out[i] = db.AdminListEpisodeCommentsRow{ID: first - int64(i), AnimeSlug: "lantern", AnimeTitle: "Фонарь", EpisodeNumber: 1, Nickname: "viewer", Body: "текст"}
	}
	return out
}

func queueArticleCommentRows(n int, first int64) []db.AdminListArticleCommentsRow {
	out := make([]db.AdminListArticleCommentsRow, n)
	for i := 0; i < n; i++ {
		out[i] = db.AdminListArticleCommentsRow{ID: first - int64(i), ArticleID: 1, ArticleSlug: "hello", ArticleTitle: "Привет", Nickname: "viewer", Body: "текст"}
	}
	return out
}

func clip(s string) string {
	if len(s) > 400 {
		return s[:400]
	}
	return s
}
