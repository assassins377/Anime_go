package server

// Пользовательский mute (ADR 0094, флаг user_mute): зритель скрывает для себя комментарии другого зрителя
// в сериях и статьях. Кнопки — в комментариях и на публичном профиле /u/{код}; список и снятие — /account/mutes.

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strconv"
	"time"

	"github.com/labstack/echo/v5"
	"github.com/labstack/echo/v5/middleware"

	"goanime/internal/catalog"
	"goanime/internal/mute"
	"goanime/internal/ratelimit"
	"goanime/internal/viewer"
	"goanime/web/templates"
	"goanime/web/view"
)

// UserMutes — операции пользовательского mute (реализует mute.Service).
type UserMutes interface {
	Mute(ctx context.Context, viewer, target int64) error
	Unmute(ctx context.Context, viewer, target int64) error
	EpisodeCommentAuthor(ctx context.Context, slug string, number int, commentID int64) (int64, error)
	ArticleCommentAuthor(ctx context.Context, slug string, commentID int64) (int64, error)
	ProfileTarget(ctx context.Context, code string) (int64, error)
	MutedSet(ctx context.Context, viewer int64) (map[int64]bool, error)
	List(ctx context.Context, viewer int64, page, perPage int) ([]mute.Entry, bool, error)
	Count(ctx context.Context, viewer int64) (int64, error)
}

const (
	mutePageSize = 20
	muteMaxPage  = 1000
	muteRPS      = 1
	muteBurst    = 20
	muteKeys     = 10000
	// CSRF профиля: cookie зрителя живёт с Path=/account и на /u/{код} не отправляется,
	// поэтому у форм профиля свой токен с Path=/u (тот же double-submit, HttpOnly, SameSite=Strict).
	profileCSRFCookie = "_csrf_profile"
)

func userMuteOn(vf view.Flags, d Deps) bool {
	return vf.UserMute && d.Mutes != nil && d.Viewers != nil && d.Admin != nil
}

func profileCSRF(secure bool) echo.MiddlewareFunc {
	return middleware.CSRFWithConfig(middleware.CSRFConfig{
		TokenLookup:    "form:_csrf",
		CookieName:     profileCSRFCookie,
		CookiePath:     "/u",
		CookieHTTPOnly: true,
		CookieSecure:   secure,
		CookieSameSite: http.SameSiteStrictMode,
		CookieMaxAge:   3600,
		ErrorHandler: func(c *echo.Context, err error) error {
			return echo.NewHTTPError(http.StatusForbidden, "")
		},
	})
}

func profileCSRFToken(c *echo.Context) string {
	t, _ := c.Get(middleware.DefaultCSRFConfig.ContextKey).(string)
	return t
}

// mutedSetFor — кого скрыл вошедший зритель; при ошибке комментарии показываются как есть (скрытие — удобство, не защита).
func mutedSetFor(c *echo.Context, d Deps, userID int64) map[int64]bool {
	ctx, cancel := context.WithTimeout(c.Request().Context(), 2*time.Second)
	defer cancel()
	set, err := d.Mutes.MutedSet(ctx, userID)
	if err != nil {
		slog.Error("mute: list", "err", err)
		return nil
	}
	return set
}

// applyEpisodeMutes — разметка комментариев серии для зрителя.
func applyEpisodeMutes(c *echo.Context, d Deps, vf view.Flags, userID int64, t *view.CommentThread) {
	if !userMuteOn(vf, d) || userID <= 0 || t.CSRF == "" {
		return
	}
	t.MuteOn = true
	set := mutedSetFor(c, d, userID)
	for i := range t.Comments {
		id := t.Comments[i].AuthorID
		// Явно true/false: срез комментариев может использоваться повторно.
		t.Comments[i].MutedByViewer = id > 0 && id != userID && set[id]
	}
}

// applyArticleMutes — разметка комментариев статьи для зрителя.
func applyArticleMutes(c *echo.Context, d Deps, vf view.Flags, userID int64, a *view.ArticlePage) {
	if !userMuteOn(vf, d) || userID <= 0 || a.CSRF == "" {
		return
	}
	a.MuteOn = true
	set := mutedSetFor(c, d, userID)
	for i := range a.Comments {
		id := a.Comments[i].AuthorID
		// Явно true/false: срез комментариев может использоваться повторно (например, кэш страницы статьи).
		a.Comments[i].MutedByViewer = id > 0 && id != userID && set[id]
	}
}

var muteNotices = map[string]string{
	"user_muted":   "mute.notice_muted",
	"user_unmuted": "mute.notice_unmuted",
}

func muteLimit(lim *ratelimit.Limiter, c *echo.Context, uid int64) error {
	if ok, wait := lim.Allow(fmt.Sprintf("m:%d", uid)); !ok {
		c.Response().Header().Set("Retry-After", ratelimit.RetryAfterSeconds(wait))
		return echo.NewHTTPError(http.StatusTooManyRequests, "")
	}
	return nil
}

// muteResult — ошибка сервиса → HTTP; nil — успех.
func muteResult(err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, mute.ErrNotFound):
		return echo.NewHTTPError(http.StatusNotFound, "")
	case errors.Is(err, mute.ErrSelf):
		return echo.NewHTTPError(http.StatusForbidden, "")
	case errors.Is(err, mute.ErrLimit):
		return echo.NewHTTPError(http.StatusConflict, "")
	}
	return err
}

func registerUserMutes(e *echo.Echo, vf view.Flags, d Deps, acctMW []echo.MiddlewareFunc) {
	if !userMuteOn(vf, d) {
		registerProfileMuteOff(e, vf)
		return
	}
	lim := ratelimit.New(muteRPS, muteBurst, muteKeys, nil)

	// commentMute — POST mute/unmute автора комментария; author находит автора видимого комментария.
	type commentMute struct {
		path     string
		mw       []echo.MiddlewareFunc
		login    func(c *echo.Context) string
		author   func(ctx context.Context, c *echo.Context, id int64) (int64, error)
		back     func(c *echo.Context) string
		validate func(c *echo.Context) bool
	}
	register := func(cm commentMute) {
		for _, unmute := range []bool{false, true} {
			action, okKey := "mute", "user_muted"
			if unmute {
				action, okKey = "unmute", "user_unmuted"
			}
			e.POST(cm.path+"/:id/"+action, func(c *echo.Context) error {
				if !cm.validate(c) {
					return echo.NewHTTPError(http.StatusNotFound, "")
				}
				s, ok := viewerSession(c, d)
				if !ok {
					return c.Redirect(http.StatusSeeOther, cm.login(c))
				}
				if !s.Confirmed {
					return c.Redirect(http.StatusSeeOther, "/account")
				}
				id, ok := parsePositiveInt64(c.Param("id"))
				if !ok {
					return echo.NewHTTPError(http.StatusNotFound, "")
				}
				if lerr := muteLimit(lim, c, s.UserID); lerr != nil {
					return lerr
				}
				ctx, cancel := context.WithTimeout(c.Request().Context(), 5*time.Second)
				defer cancel()
				author, aerr := cm.author(ctx, c, id)
				if aerr != nil {
					return muteResult(aerr)
				}
				if unmute {
					if uerr := d.Mutes.Unmute(ctx, s.UserID, author); uerr != nil {
						return uerr
					}
				} else if merr := muteResult(d.Mutes.Mute(ctx, s.UserID, author)); merr != nil {
					return merr
				}
				return c.Redirect(http.StatusSeeOther, cm.back(c)+"?ok="+okKey+"#c"+strconv.FormatInt(id, 10))
			}, cm.mw...)
		}
	}

	if commentsOn(vf, d) {
		register(commentMute{
			path: "/anime/:slug/episodes/:n/comments",
			mw:   []echo.MiddlewareFunc{noStore, sameOrigin(d.BaseURL), commentsCSRF(d.SecureCookies, nil)},
			login: func(c *echo.Context) string {
				return loginURL(c)
			},
			validate: func(c *echo.Context) bool {
				_, ok := catalog.ParseIntStrict(c.Param("n"), 1, 10000)
				return ok && catalog.ValidAnimeSlug(c.Param("slug"))
			},
			author: func(ctx context.Context, c *echo.Context, id int64) (int64, error) {
				num, _ := catalog.ParseIntStrict(c.Param("n"), 1, 10000)
				return d.Mutes.EpisodeCommentAuthor(ctx, c.Param("slug"), num, id)
			},
			back: func(c *echo.Context) string {
				return fmt.Sprintf("/anime/%s/episodes/%s", c.Param("slug"), c.Param("n"))
			},
		})
	}

	if vf.Articles && d.Articles != nil {
		register(commentMute{
			path: "/articles/:slug/comments",
			mw:   []echo.MiddlewareFunc{noStore, sameOrigin(d.BaseURL), articlesCSRF(d.SecureCookies)},
			login: func(c *echo.Context) string {
				return "/account/login?" + loginNextQuery("/articles/"+c.Param("slug"))
			},
			validate: func(c *echo.Context) bool { return catalog.ValidAnimeSlug(c.Param("slug")) },
			author: func(ctx context.Context, c *echo.Context, id int64) (int64, error) {
				return d.Mutes.ArticleCommentAuthor(ctx, c.Param("slug"), id)
			},
			back: func(c *echo.Context) string { return "/articles/" + c.Param("slug") },
		})
	}

	if profilesOn(vf, d) {
		mw := []echo.MiddlewareFunc{noStore, sameOrigin(d.BaseURL), profileCSRF(d.SecureCookies)}
		for _, unmute := range []bool{false, true} {
			action, okKey := "mute", "user_muted"
			if unmute {
				action, okKey = "unmute", "user_unmuted"
			}
			e.POST("/u/:code/"+action, func(c *echo.Context) error {
				code := c.Param("code")
				if !viewer.ValidPublicID(code) {
					return echo.NewHTTPError(http.StatusNotFound, "")
				}
				s, ok := viewerSession(c, d)
				if !ok {
					return c.Redirect(http.StatusSeeOther, "/account/login?"+loginNextQuery("/u/"+code))
				}
				if lerr := muteLimit(lim, c, s.UserID); lerr != nil {
					return lerr
				}
				ctx, cancel := context.WithTimeout(c.Request().Context(), 5*time.Second)
				defer cancel()
				target, terr := d.Mutes.ProfileTarget(ctx, code)
				if terr != nil {
					return muteResult(terr)
				}
				if unmute {
					if uerr := d.Mutes.Unmute(ctx, s.UserID, target); uerr != nil {
						return uerr
					}
				} else if merr := d.Mutes.Mute(ctx, s.UserID, target); merr != nil {
					if errors.Is(merr, mute.ErrLimit) {
						return c.Redirect(http.StatusSeeOther, "/u/"+code+"?e=limit")
					}
					return muteResult(merr)
				}
				return c.Redirect(http.StatusSeeOther, "/u/"+code+"?ok="+okKey)
			}, mw...)
		}
	}

	e.GET("/account/mutes", func(c *echo.Context) error {
		s, ok := viewerSession(c, d)
		if !ok {
			return c.Redirect(http.StatusSeeOther, "/account/login?next=%2Faccount%2Fmutes")
		}
		return renderAccountMutes(c, vf, d, s.UserID)
	}, acctMW...)

	e.POST("/account/mutes/:id/unmute", func(c *echo.Context) error {
		s, ok := viewerSession(c, d)
		if !ok {
			return c.Redirect(http.StatusSeeOther, "/account/login?next=%2Faccount%2Fmutes")
		}
		id, ok := parsePositiveInt64(c.Param("id"))
		if !ok {
			return echo.NewHTTPError(http.StatusNotFound, "")
		}
		if lerr := muteLimit(lim, c, s.UserID); lerr != nil {
			return lerr
		}
		ctx, cancel := context.WithTimeout(c.Request().Context(), 5*time.Second)
		defer cancel()
		// Удаляется только строка этого зрителя; чужой или несуществующий id ничего не меняет.
		if err := d.Mutes.Unmute(ctx, s.UserID, id); err != nil {
			return err
		}
		dest := "/account/mutes?ok=user_unmuted"
		if raw := c.FormValue("page"); raw != "" {
			if p, okp := catalog.ParseIntStrict(raw, 2, muteMaxPage); okp {
				dest = "/account/mutes?page=" + strconv.Itoa(p) + "&ok=user_unmuted"
			}
		}
		return c.Redirect(http.StatusSeeOther, dest)
	}, acctMW...)
}

func renderAccountMutes(c *echo.Context, vf view.Flags, d Deps, uid int64) error {
	page := 1
	if raw := c.QueryParam("page"); raw != "" {
		n, valid := catalog.ParseIntStrict(raw, 1, muteMaxPage)
		if !valid {
			return echo.NewHTTPError(http.StatusBadRequest, "")
		}
		page = n
	}
	ctx, cancel := context.WithTimeout(c.Request().Context(), 3*time.Second)
	defer cancel()
	entries, more, err := d.Mutes.List(ctx, uid, page, mutePageSize)
	if err != nil {
		return err
	}
	total, err := d.Mutes.Count(ctx, uid)
	if err != nil {
		return err
	}
	notice := ""
	if key, ok := muteNotices[c.QueryParam("ok")]; ok {
		notice = lt(c, key)
	}
	m := view.AccountMutes{CSRF: viewerCSRFToken(c), Notice: notice, Total: total, Page: page, HasPrev: page > 1, HasNext: more}
	for _, en := range entries {
		it := view.MutedUser{UserID: en.UserID, Name: en.Nickname, AvatarURL: avatarURL(en.AvatarKey), Initial: profileInitial(en.Nickname)}
		if it.Name == "" {
			it.Name = lt(c, "profile.default_name")
		}
		if it.Initial == "" {
			// Ник пустой или без букв и цифр: буква из отображаемого имени («Зритель» → «З»).
			it.Initial = profileInitial(it.Name)
		}
		if en.PublicID != "" {
			it.Profile = "/u/" + en.PublicID
		}
		if !en.CreatedAt.IsZero() {
			it.Since = en.CreatedAt.Format("02.01.2006")
		}
		m.Items = append(m.Items, it)
	}
	pg := view.Page{Title: lt(c, "page.mutes"), Flags: vf, Section: "account"}
	if s, ok := viewerSession(c, d); ok {
		pg.Viewer = adminDisplayName(s)
	}
	return render(c, http.StatusOK, templates.AccountMutesPage(pg, m))
}

// fillProfileMute — кнопка mute на /u/{код} для вошедшего зрителя (не на своём профиле).
func fillProfileMute(c *echo.Context, d Deps, vf view.Flags, code string, m *view.PublicProfile) {
	if !userMuteOn(vf, d) {
		return
	}
	s, ok := viewerSession(c, d)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(c.Request().Context(), 3*time.Second)
	defer cancel()
	target, err := d.Mutes.ProfileTarget(ctx, code)
	if err != nil || target == s.UserID {
		return
	}
	set := mutedSetFor(c, d, s.UserID)
	pm := view.ProfileMute{Show: true, Muted: set[target], Code: code, CSRF: profileCSRFToken(c)}
	if !pm.Show || pm.CSRF == "" {
		return
	}
	if key, ok := muteNotices[c.QueryParam("ok")]; ok {
		pm.Notice = lt(c, key)
	}
	if c.QueryParam("e") == "limit" {
		pm.Error = lt(c, "mute.error_limit")
	}
	m.Mute = pm
}

// registerProfileMuteOff — при выключенном user_mute POST /u/{код}/mute|unmute должен отдавать 404.
// Без маршрутов под /u/{код}/ узел параметра GET /u/:code — лист, и Echo v5 отдаёт параметру весь
// остаток пути: POST совпадает с путём GET /u/:code другим методом и получает 405.
// Поэтому регистрируются заглушки GET и POST, которые всегда отвечают 404.
func registerProfileMuteOff(e *echo.Echo, vf view.Flags) {
	if !vf.PublicProfiles {
		return
	}
	off := func(c *echo.Context) error { return echo.NewHTTPError(http.StatusNotFound, "") }
	for _, action := range []string{"mute", "unmute"} {
		e.GET("/u/:code/"+action, off)
		e.POST("/u/:code/"+action, off)
	}
}
