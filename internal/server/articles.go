package server

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/labstack/echo/v5"
	"github.com/labstack/echo/v5/middleware"

	"goanime/internal/article"
	"goanime/internal/catalog"
	"goanime/internal/comment"
	"goanime/internal/ratelimit"
	"goanime/web/templates"
	"goanime/web/view"
)

// Articles — публичные операции раздела «Статьи» (реализует article.Service; ADR 0034).
type Articles interface {
	List(ctx context.Context, f article.ListFilter) (view.ArticleList, error)
	Get(ctx context.Context, slug string, userID int64) (view.ArticlePage, error)
	AddComment(ctx context.Context, slug string, userID int64, ip, body string, parentID int64) (int64, error)
	EditComment(ctx context.Context, slug string, userID, commentID int64, body string) error
	DeleteOwnComment(ctx context.Context, slug string, userID, commentID int64) error
	ReportComment(ctx context.Context, slug string, userID, commentID int64, reason, details string) error
	ToggleLike(ctx context.Context, slug string, userID int64) error
	ToggleBookmark(ctx context.Context, slug string, userID int64) error
	Bookmarks(ctx context.Context, userID int64) ([]view.ArticleItem, error)
}

const articlesCSRFCookie = "_csrf_articles"

// errArticleRedirect — ответ уже отправлен (303 на вход или /account).
var errArticleRedirect = errors.New("article: redirected")

func articlesCSRF(secure bool) echo.MiddlewareFunc {
	return middleware.CSRFWithConfig(middleware.CSRFConfig{
		TokenLookup:    "form:_csrf",
		CookieName:     articlesCSRFCookie,
		CookiePath:     "/articles",
		CookieHTTPOnly: true,
		CookieSecure:   secure,
		CookieSameSite: http.SameSiteStrictMode,
		CookieMaxAge:   3600,
		ErrorHandler: func(c *echo.Context, err error) error {
			return echo.NewHTTPError(http.StatusForbidden, "")
		},
	})
}

func articlesCSRFToken(c *echo.Context) string {
	t, _ := c.Get(middleware.DefaultCSRFConfig.ContextKey).(string)
	return t
}

// registerArticles — /articles и /account/bookmarks при флаге articles, сервисе и аккаунтах зрителей.
// Гость и неподтверждённый не видят тексты; черновик/расписание/архив — тот же 404, что отсутствие (ADR 0034).
func registerArticles(e *echo.Echo, vf view.Flags, d Deps) {
	as := d.Articles
	if !vf.Articles || as == nil || d.Viewers == nil || d.Admin == nil {
		return
	}
	page := func(title, section string) view.Page {
		return view.Page{Title: title, Flags: vf, Section: section}
	}
	mw := []echo.MiddlewareFunc{noStore, sameOrigin(d.BaseURL), articlesCSRF(d.SecureCookies)}
	acctMW := []echo.MiddlewareFunc{noStore, sameOrigin(d.BaseURL), viewerCSRF(d.SecureCookies, nil)}

	confirm := func(c *echo.Context, next string) (userID int64, err error) {
		s, ok := viewerSession(c, d)
		if !ok {
			n := next
			if n == "" {
				n = c.Request().URL.RequestURI()
			}
			if err := c.Redirect(http.StatusSeeOther, "/account/login?"+loginNextQuery(n)); err != nil {
				return 0, err
			}
			return 0, errArticleRedirect
		}
		if !s.Confirmed {
			if err := c.Redirect(http.StatusSeeOther, "/account"); err != nil {
				return 0, err
			}
			return 0, errArticleRedirect
		}
		return s.UserID, nil
	}

	e.GET("/articles", func(c *echo.Context) error {
		if _, err := confirm(c, "/articles"); err != nil {
			if errors.Is(err, errArticleRedirect) {
				return nil
			}
			return err
		}
		if d.ListLimiter != nil {
			if ok, wait := d.ListLimiter.Allow(ratelimit.ClientIP(c.Request(), d.TrustLoopbackProxy)); !ok {
				c.Response().Header().Set("Retry-After", ratelimit.RetryAfterSeconds(wait))
				return echo.NewHTTPError(http.StatusTooManyRequests, "")
			}
		}
		var f article.ListFilter
		if y := strings.TrimSpace(c.QueryParam("year")); y != "" {
			n, err := strconv.Atoi(y)
			if err != nil {
				return echo.NewHTTPError(http.StatusBadRequest, "")
			}
			f.Year = n
		}
		if p := strings.TrimSpace(c.QueryParam("page")); p != "" {
			n, err := strconv.Atoi(p)
			if err != nil {
				return echo.NewHTTPError(http.StatusBadRequest, "")
			}
			f.Page = n
		}
		f.AnimeSlug = strings.TrimSpace(c.QueryParam("anime"))
		ctx, cancel := context.WithTimeout(c.Request().Context(), d.QueryTimeout)
		defer cancel()
		l, err := as.List(ctx, f)
		if err != nil {
			if errors.Is(err, article.ErrInvalid) {
				return echo.NewHTTPError(http.StatusBadRequest, "")
			}
			return err
		}
		return render(c, http.StatusOK, templates.Articles(page(lt(c, "page.articles"), "articles"), l))
	}, mw...)

	show := func(c *echo.Context, uid int64, notice, errMsg, formBody string, formErrs map[string]string, code int) error {
		slug := c.Param("slug")
		if !catalog.ValidAnimeSlug(slug) {
			return echo.NewHTTPError(http.StatusNotFound, "")
		}
		ctx, cancel := context.WithTimeout(c.Request().Context(), d.QueryTimeout)
		defer cancel()
		a, err := as.Get(ctx, slug, uid)
		if err != nil {
			if errors.Is(err, article.ErrNotFound) {
				return echo.NewHTTPError(http.StatusNotFound, "")
			}
			return err
		}
		a.CSRF = articlesCSRFToken(c)
		a.Notice, a.Error, a.FormBody, a.FormErrors = notice, errMsg, formBody, formErrs
		if notice == "" {
			if key, ok := muteNotices[c.QueryParam("ok")]; ok && userMuteOn(vf, d) {
				a.Notice = lt(c, key)
			}
		}
		applyArticleMutes(c, d, vf, uid, &a)
		return render(c, code, templates.Article(page(a.Title, "articles"), a))
	}

	e.GET("/articles/:slug", func(c *echo.Context) error {
		uid, err := confirm(c, "")
		if err != nil {
			return articleConfirmErr(err)
		}
		notice := ""
		switch c.QueryParam("ok") {
		case "comment":
			notice = lt(c, "notice.comment_added")
		case "edited":
			notice = lt(c, "notice.comment_edited")
		case "deleted":
			notice = lt(c, "notice.comment_deleted")
		case "reported":
			notice = lt(c, "notice.report_accepted")
		case "dup":
			notice = lt(c, "notice.report_dup")
		case "muted":
			notice = lt(c, "notice.muted")
		case "like":
			notice = lt(c, "notice.liked")
		case "bookmark":
			notice = lt(c, "notice.bookmarked")
		}
		return show(c, uid, notice, "", "", nil, http.StatusOK)
	}, mw...)

	back := func(c *echo.Context) string { return "/articles/" + c.Param("slug") }

	postErr := func(c *echo.Context, uid int64, err error, body string) error {
		var bad article.Invalid
		switch {
		case errors.As(err, &bad):
			return show(c, uid, "", "", body, bad, http.StatusUnprocessableEntity)
		}
		var cbad comment.Invalid
		switch {
		case errors.As(err, &cbad):
			return show(c, uid, "", "", body, article.Invalid(cbad), http.StatusUnprocessableEntity)
		case errors.Is(err, comment.ErrThrottled), errors.Is(err, article.ErrThrottled):
			c.Response().Header().Set("Retry-After", "900")
			return show(c, uid, "", lt(c, "notice.too_many"), body, nil, http.StatusTooManyRequests)
		case errors.Is(err, comment.ErrMuted):
			return c.Redirect(http.StatusSeeOther, back(c)+"?ok=muted")
		case errors.Is(err, comment.ErrDuplicate):
			return c.Redirect(http.StatusSeeOther, back(c)+"?ok=dup")
		case errors.Is(err, article.ErrNotFound), errors.Is(err, comment.ErrNotFound):
			return echo.NewHTTPError(http.StatusNotFound, "")
		case errors.Is(err, article.ErrForbidden), errors.Is(err, article.ErrEditExpired), errors.Is(err, article.ErrParent), errors.Is(err, comment.ErrForbidden), errors.Is(err, comment.ErrEditExpired), errors.Is(err, comment.ErrParent):
			return show(c, uid, "", articlePostMsg(c, err), body, nil, http.StatusForbidden)
		case err != nil:
			return err
		}
		return nil
	}

	e.POST("/articles/:slug/comments", func(c *echo.Context) error {
		uid, err := confirm(c, back(c))
		if err != nil {
			return articleConfirmErr(err)
		}
		var parent int64
		if v := strings.TrimSpace(c.FormValue("parent")); v != "" {
			n, err := strconv.ParseInt(v, 10, 64)
			if err != nil || n < 1 {
				return show(c, uid, "", lt(c, "notice.cannot_reply"), c.FormValue("body"), nil, http.StatusUnprocessableEntity)
			}
			parent = n
		}
		ctx, cancel := context.WithTimeout(c.Request().Context(), 10*time.Second)
		defer cancel()
		id, err := as.AddComment(ctx, c.Param("slug"), uid, ipKey(c.Request(), d.TrustLoopbackProxy), c.FormValue("body"), parent)
		if err != nil {
			return postErr(c, uid, err, c.FormValue("body"))
		}
		loc := back(c) + "?ok=comment"
		if id > 0 {
			loc += "#c" + strconv.FormatInt(id, 10)
		}
		return c.Redirect(http.StatusSeeOther, loc)
	}, mw...)

	commentID := func(c *echo.Context) (int64, error) {
		n, err := strconv.ParseInt(c.Param("id"), 10, 64)
		if err != nil || n < 1 {
			return 0, echo.NewHTTPError(http.StatusNotFound, "")
		}
		return n, nil
	}

	e.POST("/articles/:slug/comments/:id/edit", func(c *echo.Context) error {
		uid, err := confirm(c, back(c))
		if err != nil {
			return articleConfirmErr(err)
		}
		id, err := commentID(c)
		if err != nil {
			return err
		}
		ctx, cancel := context.WithTimeout(c.Request().Context(), 10*time.Second)
		defer cancel()
		if err := as.EditComment(ctx, c.Param("slug"), uid, id, c.FormValue("body")); err != nil {
			return postErr(c, uid, err, c.FormValue("body"))
		}
		return c.Redirect(http.StatusSeeOther, back(c)+"?ok=edited#c"+strconv.FormatInt(id, 10))
	}, mw...)

	e.POST("/articles/:slug/comments/:id/delete", func(c *echo.Context) error {
		uid, err := confirm(c, back(c))
		if err != nil {
			return articleConfirmErr(err)
		}
		id, err := commentID(c)
		if err != nil {
			return err
		}
		ctx, cancel := context.WithTimeout(c.Request().Context(), 10*time.Second)
		defer cancel()
		if err := as.DeleteOwnComment(ctx, c.Param("slug"), uid, id); err != nil {
			return postErr(c, uid, err, "")
		}
		return c.Redirect(http.StatusSeeOther, back(c)+"?ok=deleted")
	}, mw...)

	e.POST("/articles/:slug/comments/:id/report", func(c *echo.Context) error {
		uid, err := confirm(c, back(c))
		if err != nil {
			return articleConfirmErr(err)
		}
		id, err := commentID(c)
		if err != nil {
			return err
		}
		ctx, cancel := context.WithTimeout(c.Request().Context(), 10*time.Second)
		defer cancel()
		if err := as.ReportComment(ctx, c.Param("slug"), uid, id, c.FormValue("reason"), c.FormValue("details")); err != nil {
			if errors.Is(err, comment.ErrDuplicate) {
				return c.Redirect(http.StatusSeeOther, back(c)+"?ok=dup")
			}
			if errors.Is(err, comment.ErrMuted) {
				return c.Redirect(http.StatusSeeOther, back(c)+"?ok=muted")
			}
			return postErr(c, uid, err, "")
		}
		return c.Redirect(http.StatusSeeOther, back(c)+"?ok=reported")
	}, mw...)

	e.POST("/articles/:slug/like", func(c *echo.Context) error {
		uid, err := confirm(c, back(c))
		if err != nil {
			return articleConfirmErr(err)
		}
		ctx, cancel := context.WithTimeout(c.Request().Context(), 10*time.Second)
		defer cancel()
		if err := as.ToggleLike(ctx, c.Param("slug"), uid); err != nil {
			return postErr(c, uid, err, "")
		}
		return c.Redirect(http.StatusSeeOther, back(c)+"?ok=like")
	}, mw...)

	e.POST("/articles/:slug/bookmark", func(c *echo.Context) error {
		uid, err := confirm(c, back(c))
		if err != nil {
			return articleConfirmErr(err)
		}
		ctx, cancel := context.WithTimeout(c.Request().Context(), 10*time.Second)
		defer cancel()
		if err := as.ToggleBookmark(ctx, c.Param("slug"), uid); err != nil {
			return postErr(c, uid, err, "")
		}
		return c.Redirect(http.StatusSeeOther, back(c)+"?ok=bookmark")
	}, mw...)

	e.GET("/account/bookmarks", func(c *echo.Context) error {
		uid, err := confirm(c, "/account/bookmarks")
		if err != nil {
			return articleConfirmErr(err)
		}
		ctx, cancel := context.WithTimeout(c.Request().Context(), d.QueryTimeout)
		defer cancel()
		items, err := as.Bookmarks(ctx, uid)
		if err != nil {
			return err
		}
		notice := ""
		if c.QueryParam("ok") == "removed" {
			notice = lt(c, "notice.unbookmarked")
		}
		return render(c, http.StatusOK, templates.ArticleBookmarks(page(lt(c, "page.bookmarks"), ""), view.ArticleBookmarks{
			Items: items, Notice: notice, CSRF: viewerCSRFToken(c),
		}))
	}, acctMW...)
}

func loginNextQuery(next string) string {
	return url.Values{"next": {SafeNext(next)}}.Encode()
}

func articleConfirmErr(err error) error {
	if errors.Is(err, errArticleRedirect) {
		return nil
	}
	return err
}

func articlePostMsg(c *echo.Context, err error) string {
	switch {
	case errors.Is(err, article.ErrEditExpired):
		return lt(c, "notice.edit_expired")
	case errors.Is(err, article.ErrParent):
		return lt(c, "notice.cannot_reply")
	case errors.Is(err, article.ErrForbidden):
		return lt(c, "notice.action_unavailable")
	default:
		return lt(c, "notice.action_failed")
	}
}
