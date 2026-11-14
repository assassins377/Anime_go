package server

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/labstack/echo/v5"

	"goanime/internal/article"
	"goanime/internal/auth"
	"goanime/internal/db"
	"goanime/internal/manage"
	"goanime/web/templates"
	"goanime/web/view"
)

// AdminArticles — админка статей и очереди комментариев (реализует manage.Service; только CapArticles).
type AdminArticles interface {
	ListArticles(ctx context.Context, status, query string, page int) ([]db.AdminListArticlesRow, int, error)
	Article(ctx context.Context, id int64) (db.AdminGetArticleRow, error)
	PublishedAnimeOptions(ctx context.Context) ([]db.ListPublishedAnimeOptionsRow, error)
	CreateArticle(ctx context.Context, a manage.Actor, in manage.ArticleInput) (int64, error)
	SaveArticle(ctx context.Context, a manage.Actor, id int64, in manage.ArticleInput) error
	PublishArticle(ctx context.Context, a manage.Actor, id int64, when time.Time) error
	ArchiveArticle(ctx context.Context, a manage.Actor, id int64) error
	DraftArticle(ctx context.Context, a manage.Actor, id int64) error
	ArticleRevisions(ctx context.Context, id int64) ([]db.ListArticleRevisionsRow, error)
	ArticleRevision(ctx context.Context, articleID, revID int64) (db.GetArticleRevisionRow, error)
	RestoreArticleRevision(ctx context.Context, a manage.Actor, articleID, revID int64) error
	ListArticleComments(ctx context.Context, filter string, before, after int64) ([]db.AdminListArticleCommentsRow, error)
	HideArticleComment(ctx context.Context, a manage.Actor, id int64) error
	UnhideArticleComment(ctx context.Context, a manage.Actor, id int64) error
	DeleteArticleComment(ctx context.Context, a manage.Actor, id int64) error
}

func articleStatusLabel(status string, published time.Time, valid bool) string {
	switch status {
	case "draft":
		return "Черновик"
	case "archived":
		return "Архив"
	case "published":
		if valid && published.After(time.Now().UTC()) {
			return "По расписанию"
		}
		return "Опубликована"
	default:
		return status
	}
}

func articleActionLabel(a string) string {
	switch a {
	case "create":
		return "создание"
	case "save":
		return "сохранение"
	case "publish":
		return "публикация"
	case "schedule":
		return "расписание"
	case "archive":
		return "архив"
	case "draft":
		return "черновик"
	case "restore":
		return "восстановление"
	default:
		return a
	}
}

func registerAdminArticles(e *echo.Echo, k *adminKit, h func(func(*echo.Context, auth.Session) error) echo.HandlerFunc,
	id func(*echo.Context, string) (int64, error), notFound func(error) error, redirect func(*echo.Context, string, string, string) error,
	bar func(*echo.Context, auth.Session, string) view.AdminBar, page func(string) view.Page) {
	aa := k.d.AdminArticles
	if aa == nil || !k.d.Flags.Enabled("articles") {
		return
	}

	input := func(c *echo.Context) manage.ArticleInput {
		return manage.ArticleInput{
			Slug: c.FormValue("slug"), Title: c.FormValue("title"), TitleEn: c.FormValue("title_en"), Lead: c.FormValue("lead"), LeadEn: c.FormValue("lead_en"),
			Body: c.FormValue("body"), BodyEn: c.FormValue("body_en"), AnimeID: c.FormValue("anime_id"),
		}
	}

	options := func(ctx context.Context, selected int64) []view.Option {
		rows, err := aa.PublishedAnimeOptions(ctx)
		if err != nil {
			return nil
		}
		out := make([]view.Option, 0, len(rows))
		for _, r := range rows {
			out = append(out, view.Option{Value: strconv.FormatInt(r.ID, 10), Label: r.Title, Selected: r.ID == selected})
		}
		return out
	}

	formFrom := func(c *echo.Context, s auth.Session, r db.AdminGetArticleRow, errs map[string]string, in *manage.ArticleInput) view.AdminArticleForm {
		f := view.AdminArticleForm{
			Bar: bar(c, s, "articles"), Notice: adminNotices[c.QueryParam("ok")], Error: adminErrors[c.QueryParam("e")],
			ID: r.ID, Slug: r.Slug, Title: r.Title, TitleEn: r.TitleEn, Lead: r.Lead, LeadEn: r.LeadEn, Body: r.Body, BodyEn: r.BodyEn, Status: r.Status,
			StatusLabel: articleStatusLabel(r.Status, r.PublishedAt.Time, r.PublishedAt.Valid),
			Errors:      errs, PreviewHTML: article.RenderMarkdown(r.Body),
		}
		if r.AnimeID.Valid {
			f.AnimeID = r.AnimeID.Int64
		}
		if r.PublishedAt.Valid {
			f.PublishedAt = fmtTime(r.PublishedAt.Time)
		}
		if in != nil {
			f.Slug, f.Title, f.TitleEn, f.Lead, f.LeadEn, f.Body, f.BodyEn = in.Slug, in.Title, in.TitleEn, in.Lead, in.LeadEn, in.Body, in.BodyEn
			if id, err := strconv.ParseInt(in.AnimeID, 10, 64); err == nil {
				f.AnimeID = id
			}
		}
		ctx, cancel := k.timeout(c)
		defer cancel()
		f.AnimeOptions = options(ctx, f.AnimeID)
		return f
	}

	e.GET("/admin/articles", h(func(c *echo.Context, s auth.Session) error {
		status, q := c.QueryParam("status"), c.QueryParam("q")
		pageNo := 1
		if v := c.QueryParam("page"); v != "" {
			n, err := strconv.Atoi(v)
			if err != nil || n < 1 {
				return echo.NewHTTPError(http.StatusBadRequest, "")
			}
			pageNo = n
		}
		ctx, cancel := k.timeout(c)
		defer cancel()
		rows, total, err := aa.ListArticles(ctx, status, q, pageNo)
		if err != nil {
			return err
		}
		pages := 1
		if total > 0 {
			pages = (total + manage.PageSize - 1) / manage.PageSize
		}
		m := view.AdminArticles{Bar: bar(c, s, "articles"), Notice: adminNotices[c.QueryParam("ok")],
			Error: adminErrors[c.QueryParam("e")], Status: status, Query: q, Page: pageNo, Pages: pages}
		for _, r := range rows {
			row := view.AdminArticleRow{ID: r.ID, Slug: r.Slug, Title: r.Title, Status: r.Status,
				StatusLabel: articleStatusLabel(r.Status, r.PublishedAt.Time, r.PublishedAt.Valid)}
			if r.PublishedAt.Valid {
				row.Published = fmtTime(r.PublishedAt.Time)
			}
			if r.AnimeTitle.Valid {
				row.AnimeTitle = r.AnimeTitle.String
			}
			m.Items = append(m.Items, row)
		}
		return render(c, http.StatusOK, templates.AdminArticlesPage(page("Статьи"), m))
	}), k.mw...)

	e.GET("/admin/articles/new", h(func(c *echo.Context, s auth.Session) error {
		ctx, cancel := k.timeout(c)
		defer cancel()
		f := view.AdminArticleForm{Bar: bar(c, s, "articles"), IsNew: true, AnimeOptions: options(ctx, 0)}
		return render(c, http.StatusOK, templates.AdminArticleFormPage(page("Новая статья"), f))
	}), k.mw...)

	e.POST("/admin/articles", h(func(c *echo.Context, s auth.Session) error {
		in := input(c)
		ctx, cancel := k.timeout(c)
		defer cancel()
		id, err := aa.CreateArticle(ctx, k.actor(c, s), in)
		var bad manage.Invalid
		switch {
		case errors.As(err, &bad):
			f := view.AdminArticleForm{Bar: bar(c, s, "articles"), IsNew: true, Slug: in.Slug, Title: in.Title, Lead: in.Lead, Body: in.Body, Errors: bad, AnimeOptions: options(ctx, 0)}
			if aid, e2 := strconv.ParseInt(in.AnimeID, 10, 64); e2 == nil {
				f.AnimeID = aid
				f.AnimeOptions = options(ctx, aid)
			}
			return render(c, http.StatusUnprocessableEntity, templates.AdminArticleFormPage(page("Новая статья"), f))
		case errors.Is(err, manage.ErrConflict):
			f := view.AdminArticleForm{Bar: bar(c, s, "articles"), IsNew: true, Slug: in.Slug, Title: in.Title, Lead: in.Lead, Body: in.Body,
				Errors: map[string]string{"slug": "Такой слаг уже занят."}, AnimeOptions: options(ctx, 0)}
			return render(c, http.StatusConflict, templates.AdminArticleFormPage(page("Новая статья"), f))
		case err != nil:
			return err
		}
		return redirect(c, fmt.Sprintf("/admin/articles/%d", id), "ok", "article_created")
	}), k.mw...)

	e.GET("/admin/articles/:id", h(func(c *echo.Context, s auth.Session) error {
		aid, err := id(c, "id")
		if err != nil {
			return err
		}
		ctx, cancel := k.timeout(c)
		defer cancel()
		r, err := aa.Article(ctx, aid)
		if err != nil {
			return notFound(err)
		}
		return render(c, http.StatusOK, templates.AdminArticleFormPage(page(r.Title), formFrom(c, s, r, nil, nil)))
	}), k.mw...)

	e.POST("/admin/articles/:id", h(func(c *echo.Context, s auth.Session) error {
		aid, err := id(c, "id")
		if err != nil {
			return err
		}
		in := input(c)
		ctx, cancel := k.timeout(c)
		defer cancel()
		err = aa.SaveArticle(ctx, k.actor(c, s), aid, in)
		var bad manage.Invalid
		switch {
		case errors.As(err, &bad), errors.Is(err, manage.ErrConflict):
			r, e2 := aa.Article(ctx, aid)
			if e2 != nil {
				return notFound(e2)
			}
			errs := map[string]string{}
			if errors.As(err, &bad) {
				errs = bad
			} else {
				errs["slug"] = "Такой слаг уже занят."
			}
			code := http.StatusUnprocessableEntity
			if errors.Is(err, manage.ErrConflict) {
				code = http.StatusConflict
			}
			return render(c, code, templates.AdminArticleFormPage(page(r.Title), formFrom(c, s, r, errs, &in)))
		case errors.Is(err, manage.ErrNotFound):
			return echo.NewHTTPError(http.StatusNotFound, "")
		case err != nil:
			return err
		}
		return redirect(c, fmt.Sprintf("/admin/articles/%d", aid), "ok", "article_saved")
	}), k.mw...)

	e.POST("/admin/articles/:id/publish", h(func(c *echo.Context, s auth.Session) error {
		aid, err := id(c, "id")
		if err != nil {
			return err
		}
		ctx, cancel := k.timeout(c)
		defer cancel()
		err = aa.PublishArticle(ctx, k.actor(c, s), aid, time.Time{})
		if errors.Is(err, manage.ErrNotFound) {
			return echo.NewHTTPError(http.StatusNotFound, "")
		}
		if errors.Is(err, manage.ErrNoChange) {
			return redirect(c, fmt.Sprintf("/admin/articles/%d", aid), "ok", "nochange")
		}
		if err != nil {
			return err
		}
		return redirect(c, fmt.Sprintf("/admin/articles/%d", aid), "ok", "article_published")
	}), k.mw...)
	e.POST("/admin/articles/:id/schedule", h(func(c *echo.Context, s auth.Session) error {
		aid, err := id(c, "id")
		if err != nil {
			return err
		}
		when, err := manage.ParseAdminArticleTime(c.FormValue("published_at"))
		ctx, cancel := k.timeout(c)
		defer cancel()
		if err != nil {
			r, e2 := aa.Article(ctx, aid)
			if e2 != nil {
				return notFound(e2)
			}
			f := formFrom(c, s, r, map[string]string{"published_at": "Укажите дату и время в формате ГГГГ-ММ-ДД ЧЧ:ММ (UTC)."}, nil)
			f.PublishedAt = c.FormValue("published_at")
			return render(c, http.StatusUnprocessableEntity, templates.AdminArticleFormPage(page(r.Title), f))
		}
		err = aa.PublishArticle(ctx, k.actor(c, s), aid, when)
		if errors.Is(err, manage.ErrNotFound) {
			return echo.NewHTTPError(http.StatusNotFound, "")
		}
		if err != nil {
			return err
		}
		return redirect(c, fmt.Sprintf("/admin/articles/%d", aid), "ok", "article_scheduled")
	}), k.mw...)
	e.POST("/admin/articles/:id/archive", h(func(c *echo.Context, s auth.Session) error {
		aid, err := id(c, "id")
		if err != nil {
			return err
		}
		ctx, cancel := k.timeout(c)
		defer cancel()
		err = aa.ArchiveArticle(ctx, k.actor(c, s), aid)
		if errors.Is(err, manage.ErrNotFound) {
			return echo.NewHTTPError(http.StatusNotFound, "")
		}
		if errors.Is(err, manage.ErrNoChange) {
			return redirect(c, fmt.Sprintf("/admin/articles/%d", aid), "ok", "nochange")
		}
		if err != nil {
			return err
		}
		return redirect(c, fmt.Sprintf("/admin/articles/%d", aid), "ok", "article_archived")
	}), k.mw...)
	e.POST("/admin/articles/:id/draft", h(func(c *echo.Context, s auth.Session) error {
		aid, err := id(c, "id")
		if err != nil {
			return err
		}
		ctx, cancel := k.timeout(c)
		defer cancel()
		err = aa.DraftArticle(ctx, k.actor(c, s), aid)
		if errors.Is(err, manage.ErrNotFound) {
			return echo.NewHTTPError(http.StatusNotFound, "")
		}
		if errors.Is(err, manage.ErrNoChange) {
			return redirect(c, fmt.Sprintf("/admin/articles/%d", aid), "ok", "nochange")
		}
		if err != nil {
			return err
		}
		return redirect(c, fmt.Sprintf("/admin/articles/%d", aid), "ok", "article_draft")
	}), k.mw...)

	e.GET("/admin/articles/:id/revisions", h(func(c *echo.Context, s auth.Session) error {
		aid, err := id(c, "id")
		if err != nil {
			return err
		}
		ctx, cancel := k.timeout(c)
		defer cancel()
		r, err := aa.Article(ctx, aid)
		if err != nil {
			return notFound(err)
		}
		rows, err := aa.ArticleRevisions(ctx, aid)
		if err != nil {
			return err
		}
		m := view.AdminArticleRevisions{Bar: bar(c, s, "articles"), ID: aid, Title: r.Title, Slug: r.Slug, Notice: adminNotices[c.QueryParam("ok")]}
		for _, it := range rows {
			m.Items = append(m.Items, view.AdminRevisionRow{ID: it.ID, Action: articleActionLabel(it.Action), Title: it.Title, Status: it.Status, Actor: it.Actor, When: fmtTime(it.CreatedAt.Time)})
		}
		return render(c, http.StatusOK, templates.AdminArticleRevisionsPage(page("История статьи"), m))
	}), k.mw...)

	e.GET("/admin/articles/:id/revisions/:rid", h(func(c *echo.Context, s auth.Session) error {
		aid, err := id(c, "id")
		if err != nil {
			return err
		}
		rid, err := id(c, "rid")
		if err != nil {
			return err
		}
		ctx, cancel := k.timeout(c)
		defer cancel()
		r, err := aa.Article(ctx, aid)
		if err != nil {
			return notFound(err)
		}
		rev, err := aa.ArticleRevision(ctx, aid, rid)
		if err != nil {
			return notFound(err)
		}
		m := view.AdminArticleRevision{
			Bar: bar(c, s, "articles"), ArticleID: aid, Title: rev.Title, RevID: rev.ID,
			Action: articleActionLabel(rev.Action), Actor: rev.Actor, When: fmtTime(rev.CreatedAt.Time),
			Slug: rev.Slug, Lead: rev.Lead, Body: rev.Body, BodyHTML: article.RenderMarkdown(rev.Body), Status: rev.Status,
		}
		_ = r
		return render(c, http.StatusOK, templates.AdminArticleRevisionPage(page("Правка статьи"), m))
	}), k.mw...)

	e.POST("/admin/articles/:id/revisions/:rid/restore", h(func(c *echo.Context, s auth.Session) error {
		aid, err := id(c, "id")
		if err != nil {
			return err
		}
		rid, err := id(c, "rid")
		if err != nil {
			return err
		}
		ctx, cancel := k.timeout(c)
		defer cancel()
		err = aa.RestoreArticleRevision(ctx, k.actor(c, s), aid, rid)
		if errors.Is(err, manage.ErrNotFound) || errors.Is(err, manage.ErrConflict) {
			return notFound(err)
		}
		if err != nil {
			return err
		}
		return redirect(c, fmt.Sprintf("/admin/articles/%d", aid), "ok", "article_restored")
	}), k.mw...)

	e.GET("/admin/article-comments", h(func(c *echo.Context, s auth.Session) error {
		filter := c.QueryParam("filter")
		before, after, err := parseQueueCursor(c.QueryParam("before"), c.QueryParam("after"))
		if err != nil {
			return echo.NewHTTPError(http.StatusBadRequest, "")
		}
		ctx, cancel := k.timeout(c)
		defer cancel()
		rows, err := aa.ListArticleComments(ctx, filter, before, after)
		if err != nil {
			return err
		}
		m := view.AdminArticleComments{Bar: bar(c, s, "articles"), Filter: filter, Notice: adminNotices[c.QueryParam("ok")]}
		for _, r := range rows {
			m.Items = append(m.Items, view.AdminArticleComment{
				ID: r.ID, ArticleID: r.ArticleID, ArticleSlug: r.ArticleSlug, ArticleTitle: r.ArticleTitle,
				Author: commentAuthorAdmin(r.Nickname, r.ViewerEmail), Body: r.Body, When: fmtTime(r.CreatedAt.Time),
				Hidden: r.HiddenAt.Valid, Deleted: r.DeletedAt.Valid, Reported: r.ReportedAt.Valid,
			})
		}
		if len(rows) > 0 {
			q := url.Values{}
			if filter != "" {
				q.Set("filter", filter)
			}
			m.Prev, m.Next = queuePager("/admin/article-comments", q, len(rows), rows[0].ID, rows[len(rows)-1].ID, before, after)
		}
		return render(c, http.StatusOK, templates.AdminArticleCommentsPage(page("Комментарии к статьям"), m))
	}), k.mw...)

	commentAct := func(path, ok string, fn func(ctx context.Context, a manage.Actor, id int64) error) {
		e.POST(path, h(func(c *echo.Context, s auth.Session) error {
			cid, err := id(c, "id")
			if err != nil {
				return err
			}
			ctx, cancel := k.timeout(c)
			defer cancel()
			err = fn(ctx, k.actor(c, s), cid)
			if errors.Is(err, manage.ErrNotFound) || errors.Is(err, manage.ErrNoChange) {
				return redirect(c, "/admin/article-comments", "ok", "nochange")
			}
			if err != nil {
				return err
			}
			return redirect(c, "/admin/article-comments", "ok", ok)
		}), k.mw...)
	}
	commentAct("/admin/article-comments/:id/hide", "comment_hidden", aa.HideArticleComment)
	commentAct("/admin/article-comments/:id/unhide", "comment_shown", aa.UnhideArticleComment)
	commentAct("/admin/article-comments/:id/delete", "comment_deleted", aa.DeleteArticleComment)
}

func commentAuthorAdmin(nick, email string) string {
	if nick != "" {
		return nick
	}
	if email != "" {
		return "Зритель"
	}
	return "Удалённый аккаунт"
}
