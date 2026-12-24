package server

// Комментарии к сериям (L4, флаг episode_comments; ADR 0036). Те же правила, что у комментариев
// к статьям: CSRF, лимиты, экранирование, ответы одного уровня, правка/удаление 15 мин, жалоба.

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/labstack/echo/v5"
	"github.com/labstack/echo/v5/middleware"

	"goanime/internal/catalog"
	"goanime/internal/comment"
	"goanime/internal/moderation"
	"goanime/web/templates"
	"goanime/web/view"
)

// EpisodeComments — публичные комментарии к сериям (реализует comment.Service).
type EpisodeComments interface {
	Thread(ctx context.Context, slug string, number, userID int64, country string) (view.CommentThread, error)
	Add(ctx context.Context, slug string, number, userID int64, country, body string, parentID int64) (int64, error)
	Edit(ctx context.Context, slug string, number, userID, commentID int64, country, body string) error
	DeleteOwn(ctx context.Context, slug string, number, userID, commentID int64, country string) error
	Report(ctx context.Context, slug string, number, userID, commentID int64, country, reason, details string) error
}

const commentsCSRFCookie = "_csrf_comments"

func commentsOn(vf view.Flags, d Deps) bool {
	return vf.EpisodeComments && d.Comments != nil && d.Viewers != nil && d.Admin != nil
}

func commentsCSRF(secure bool, skipper middleware.Skipper) echo.MiddlewareFunc {
	return middleware.CSRFWithConfig(middleware.CSRFConfig{
		TokenLookup:    "form:_csrf",
		CookieName:     commentsCSRFCookie,
		CookiePath:     "/anime",
		CookieHTTPOnly: true,
		CookieSecure:   secure,
		CookieSameSite: http.SameSiteStrictMode,
		CookieMaxAge:   12 * 3600,
		Skipper:        skipper,
		ErrorHandler: func(c *echo.Context, err error) error {
			return echo.NewHTTPError(http.StatusForbidden, "")
		},
	})
}

func commentsCSRFToken(c *echo.Context) string {
	t, _ := c.Get(middleware.DefaultCSRFConfig.ContextKey).(string)
	return t
}

func commentsSkipGuest(d Deps) middleware.Skipper {
	return func(c *echo.Context) bool {
		_, ok := viewerSession(c, d)
		return !ok
	}
}

// commentsFor — блок комментариев на странице серии.
func commentsFor(c *echo.Context, d Deps, ep *view.EpisodePage) {
	if d.Comments == nil {
		return
	}
	t := view.CommentThread{AnimeSlug: ep.AnimeSlug, Number: ep.Number}
	s, ok := viewerSession(c, d)
	if !ok {
		t.GuestLogin = loginURL(c)
		ep.Comments = t
		return
	}
	h := c.Response().Header()
	h.Set("Cache-Control", "private, no-store")
	h.Add("Vary", "Cookie")
	if !s.Confirmed {
		t.Error = lt(c, "notice.confirm_to_comment")
		ep.Comments = t
		return
	}
	ctx, cancel := context.WithTimeout(c.Request().Context(), 3*time.Second)
	defer cancel()
	thread, err := d.Comments.Thread(ctx, ep.AnimeSlug, int64(ep.Number), s.UserID, viewerCountry(c.Request(), d))
	if err != nil {
		if errors.Is(err, comment.ErrNotFound) {
			// Нет прав на просмотр — нить не показываем (как HLS).
			ep.Comments = view.CommentThread{}
			return
		}
		slog.Error("episode: comments", "err", err)
		t.Error = lt(c, "notice.comments_off")
		ep.Comments = t
		return
	}
	thread.CSRF = commentsCSRFToken(c)
	thread.CanPost = true
	if d.Moderation != nil {
		muted, err := d.Moderation.Has(ctx, s.UserID, moderation.KindComments)
		if err != nil {
			slog.Error("episode: comments mute", "err", err)
		} else if muted {
			thread.CanPost = false
			thread.Muted = true
			thread.MutedText = lt(c, "notice.muted_temp")
		}
	}
	if q := c.QueryParam("ok"); q != "" {
		if key, ok := commentNotices[q]; ok {
			thread.Notice = lt(c, key)
		} else if key, ok := muteNotices[q]; ok && userMuteOn(ViewFlags(d.Flags), d) {
			thread.Notice = lt(c, key)
		}
	}
	applyEpisodeMutes(c, d, ViewFlags(d.Flags), s.UserID, &thread)
	ep.Comments = thread
}

var commentNotices = map[string]string{
	"added":    "notice.comment_added",
	"edited":   "notice.comment_edited",
	"deleted":  "notice.comment_deleted",
	"reported": "notice.report_ok",
	"dup":      "notice.report_dup",
	"muted":    "notice.muted",
}

func registerEpisodeComments(e *echo.Echo, vf view.Flags, d Deps) {
	if !commentsOn(vf, d) {
		return
	}
	cs := d.Comments
	mw := []echo.MiddlewareFunc{noStore, sameOrigin(d.BaseURL), commentsCSRF(d.SecureCookies, nil)}
	back := func(c *echo.Context) string {
		return fmt.Sprintf("/anime/%s/episodes/%s", c.Param("slug"), c.Param("n"))
	}
	confirm := func(c *echo.Context) (int64, error) {
		s, ok := viewerSession(c, d)
		if !ok {
			if err := c.Redirect(http.StatusSeeOther, loginURL(c)); err != nil {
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
	cid := func(c *echo.Context) (int64, error) {
		id, ok := catalog.ParseIntStrict(c.Param("id"), 1, 1<<31-1)
		if !ok {
			return 0, echo.NewHTTPError(http.StatusNotFound, "")
		}
		return int64(id), nil
	}
	postErr := func(c *echo.Context, userID int64, err error, body string) error {
		slug, n := c.Param("slug"), c.Param("n")
		num, ok := catalog.ParseIntStrict(n, 1, 10000)
		if !ok || !catalog.ValidAnimeSlug(slug) {
			return echo.NewHTTPError(http.StatusNotFound, "")
		}
		switch {
		case errors.Is(err, comment.ErrNotFound):
			return echo.NewHTTPError(http.StatusNotFound, "")
		case errors.Is(err, comment.ErrThrottled):
			c.Response().Header().Set("Retry-After", "60")
			return echo.NewHTTPError(http.StatusTooManyRequests, "")
		case errors.Is(err, comment.ErrMuted):
			return c.Redirect(http.StatusSeeOther, back(c)+"?ok=muted")
		case errors.Is(err, comment.ErrDuplicate):
			return c.Redirect(http.StatusSeeOther, back(c)+"?ok=dup")
		case errors.Is(err, comment.ErrForbidden), errors.Is(err, comment.ErrEditExpired), errors.Is(err, comment.ErrParent):
			return echo.NewHTTPError(http.StatusForbidden, "")
		}
		var inv comment.Invalid
		if !errors.As(err, &inv) {
			return err
		}
		ctx, cancel := context.WithTimeout(c.Request().Context(), 3*time.Second)
		defer cancel()
		t, lerr := cs.Thread(ctx, slug, int64(num), userID, viewerCountry(c.Request(), d))
		if lerr != nil {
			if errors.Is(lerr, comment.ErrNotFound) {
				return echo.NewHTTPError(http.StatusNotFound, "")
			}
			return lerr
		}
		t.CSRF, t.FormBody, t.FormErrors, t.CanPost = commentsCSRFToken(c), body, inv, true
		// Нужна страница серии целиком — вернём только ошибки как редирект с query, если эпизод не загрузится.
		p, err := d.Pages.Episode(ctx, slug, num)
		if err != nil {
			if errors.Is(err, catalog.ErrNotFound) {
				return echo.NewHTTPError(http.StatusNotFound, "")
			}
			return err
		}
		p.Player = playerFor(c, d, p.ID)
		applyEpisodeMutes(c, d, vf, userID, &t)
		p.Comments = t
		return render(c, http.StatusUnprocessableEntity, templates.Episode(view.Page{Title: p.AnimeTitle, Flags: vf, Section: "catalog"}, p))
	}
	act := func(path string, fn func(*echo.Context, int64, int64) error, ok string) {
		e.POST(path, func(c *echo.Context) error {
			uid, err := confirm(c)
			if err != nil {
				return articleConfirmErr(err)
			}
			id, err := cid(c)
			if err != nil {
				return err
			}
			ctx, cancel := context.WithTimeout(c.Request().Context(), 10*time.Second)
			defer cancel()
			_ = ctx
			if err := fn(c, uid, id); err != nil {
				return postErr(c, uid, err, c.FormValue("body"))
			}
			return c.Redirect(http.StatusSeeOther, back(c)+"?ok="+ok)
		}, mw...)
	}
	e.POST("/anime/:slug/episodes/:n/comments", func(c *echo.Context) error {
		uid, err := confirm(c)
		if err != nil {
			return articleConfirmErr(err)
		}
		slug := c.Param("slug")
		num, ok := catalog.ParseIntStrict(c.Param("n"), 1, 10000)
		if !ok || !catalog.ValidAnimeSlug(slug) {
			return echo.NewHTTPError(http.StatusNotFound, "")
		}
		var parent int64
		if p := strings.TrimSpace(c.FormValue("parent")); p != "" {
			v, ok := catalog.ParseIntStrict(p, 1, 1<<31-1)
			if !ok {
				return echo.NewHTTPError(http.StatusBadRequest, "")
			}
			parent = int64(v)
		}
		ctx, cancel := context.WithTimeout(c.Request().Context(), 10*time.Second)
		defer cancel()
		if _, err := cs.Add(ctx, slug, int64(num), uid, viewerCountry(c.Request(), d), c.FormValue("body"), parent); err != nil {
			return postErr(c, uid, err, c.FormValue("body"))
		}
		return c.Redirect(http.StatusSeeOther, back(c)+"?ok=added")
	}, mw...)
	act("/anime/:slug/episodes/:n/comments/:id/edit", func(c *echo.Context, uid, id int64) error {
		ctx, cancel := context.WithTimeout(c.Request().Context(), 10*time.Second)
		defer cancel()
		slug := c.Param("slug")
		num, ok := catalog.ParseIntStrict(c.Param("n"), 1, 10000)
		if !ok {
			return comment.ErrNotFound
		}
		return cs.Edit(ctx, slug, int64(num), uid, id, viewerCountry(c.Request(), d), c.FormValue("body"))
	}, "edited")
	act("/anime/:slug/episodes/:n/comments/:id/delete", func(c *echo.Context, uid, id int64) error {
		ctx, cancel := context.WithTimeout(c.Request().Context(), 10*time.Second)
		defer cancel()
		slug := c.Param("slug")
		num, ok := catalog.ParseIntStrict(c.Param("n"), 1, 10000)
		if !ok {
			return comment.ErrNotFound
		}
		return cs.DeleteOwn(ctx, slug, int64(num), uid, id, viewerCountry(c.Request(), d))
	}, "deleted")
	act("/anime/:slug/episodes/:n/comments/:id/report", func(c *echo.Context, uid, id int64) error {
		ctx, cancel := context.WithTimeout(c.Request().Context(), 10*time.Second)
		defer cancel()
		slug := c.Param("slug")
		num, ok := catalog.ParseIntStrict(c.Param("n"), 1, 10000)
		if !ok {
			return comment.ErrNotFound
		}
		return cs.Report(ctx, slug, int64(num), uid, id, viewerCountry(c.Request(), d), c.FormValue("reason"), c.FormValue("details"))
	}, "reported")
}

func registerViewerAppeals(e *echo.Echo, vf view.Flags, d Deps, mw []echo.MiddlewareFunc, csrfTok func(*echo.Context) string) {
	if d.Moderation == nil || d.Viewers == nil {
		return
	}
	page := func(title string) view.Page {
		return view.Page{Title: title, Flags: vf, Section: "account"}
	}
	e.GET("/account/appeals/:id", func(c *echo.Context) error {
		s, ok := viewerSession(c, d)
		if !ok {
			return c.Redirect(http.StatusSeeOther, loginURL(c))
		}
		id, okp := catalog.ParseIntStrict(c.Param("id"), 1, 1<<31-1)
		if !okp {
			return echo.NewHTTPError(http.StatusNotFound, "")
		}
		ctx, cancel := context.WithTimeout(c.Request().Context(), 3*time.Second)
		defer cancel()
		notices, err := d.Moderation.Active(ctx, s.UserID)
		if err != nil {
			return err
		}
		var n view.SanctionNotice
		for _, x := range notices {
			if x.ID == int64(id) {
				n = x
				break
			}
		}
		if n.ID == 0 {
			// Уже снята или чужая — 404, без перечисления чужих id.
			return echo.NewHTTPError(http.StatusNotFound, "")
		}
		f := view.AppealForm{CSRF: csrfTok(c), Sanction: n, Notice: c.QueryParam("ok")}
		if !n.CanAppeal {
			f.Error = lt(c, "error.appeal_exists")
		}
		return render(c, http.StatusOK, templates.AccountAppeal(page(lt(c, "page.appeal")), f))
	}, mw...)
	e.POST("/account/appeals/:id", func(c *echo.Context) error {
		s, ok := viewerSession(c, d)
		if !ok {
			return c.Redirect(http.StatusSeeOther, loginURL(c))
		}
		id, okp := catalog.ParseIntStrict(c.Param("id"), 1, 1<<31-1)
		if !okp {
			return echo.NewHTTPError(http.StatusNotFound, "")
		}
		ctx, cancel := context.WithTimeout(c.Request().Context(), 10*time.Second)
		defer cancel()
		_, err := d.Moderation.Appeal(ctx, s.UserID, int64(id), c.FormValue("body"))
		switch {
		case errors.Is(err, moderation.ErrNotFound), errors.Is(err, moderation.ErrForbidden):
			return echo.NewHTTPError(http.StatusNotFound, "")
		case errors.Is(err, moderation.ErrAlready):
			return c.Redirect(http.StatusSeeOther, fmt.Sprintf("/account/appeals/%d?ok=already", id))
		}
		var inv comment.Invalid
		if errors.As(err, &inv) {
			notices, nerr := d.Moderation.Active(ctx, s.UserID)
			if nerr != nil {
				return nerr
			}
			var n view.SanctionNotice
			for _, x := range notices {
				if x.ID == int64(id) {
					n = x
					break
				}
			}
			f := view.AppealForm{CSRF: csrfTok(c), Sanction: n, Body: c.FormValue("body"), FormErrors: inv}
			return render(c, http.StatusUnprocessableEntity, templates.AccountAppeal(page(lt(c, "page.appeal")), f))
		}
		if err != nil {
			return err
		}
		return c.Redirect(http.StatusSeeOther, "/account?ok=appeal")
	}, mw...)
}
