package server

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/labstack/echo/v5"

	"goanime/internal/catalog"
	"goanime/internal/i18n"
	"goanime/internal/notify"
	"goanime/internal/ratelimit"
	"goanime/web/templates"
	"goanime/web/view"
)

// EpisodeNotify — подписки и отписка от писем о сериях (ADR 0052).
type EpisodeNotify interface {
	ToggleFollow(ctx context.Context, userID int64, slug string) (following bool, err error)
	Followed(ctx context.Context, userID, animeID int64) (bool, error)
	ListFollows(ctx context.Context, userID int64, lang i18n.Lang) ([]view.AccountFollow, error)
	Prefs(ctx context.Context, userID int64) (optedOut, confirmed bool, err error)
	OptIn(ctx context.Context, userID int64) error
	Unsubscribe(ctx context.Context, token string, unfollow bool) (ok bool, title, slug string, err error)
	UnsubLookup(ctx context.Context, token string, lang i18n.Lang) (ok bool, title, slug string, err error)
}

const (
	followRPS   = 1
	followBurst = 10
	followKeys  = 10000
	UnsubPath   = "/account/notifications/unsubscribe"
)

func followsOn(vf view.Flags, d Deps) bool {
	return vf.EpisodeNotifications && d.Follows != nil && d.Viewers != nil && d.Admin != nil
}

func registerFollows(e *echo.Echo, vf view.Flags, d Deps, mw []echo.MiddlewareFunc) {
	if !followsOn(vf, d) {
		return
	}
	lim := ratelimit.New(followRPS, followBurst, followKeys, nil)
	e.POST("/account/follows/:slug", func(c *echo.Context) error {
		slug := c.Param("slug")
		if !catalog.ValidAnimeSlug(slug) {
			return echo.NewHTTPError(http.StatusNotFound, "")
		}
		back := "/anime/" + slug
		if c.FormValue("from") == "account" {
			back = "/account"
		}
		login := "/account/login?" + url.Values{"next": {"/anime/" + slug}}.Encode()
		s, ok := viewerSession(c, d)
		if !ok {
			return c.Redirect(http.StatusSeeOther, login)
		}
		if ok, wait := lim.Allow(fmt.Sprintf("f:%d", s.UserID)); !ok {
			c.Response().Header().Set("Retry-After", ratelimit.RetryAfterSeconds(wait))
			return echo.NewHTTPError(http.StatusTooManyRequests, "")
		}
		ctx, cancel := context.WithTimeout(c.Request().Context(), 3*time.Second)
		defer cancel()
		following, err := d.Follows.ToggleFollow(ctx, s.UserID, slug)
		switch {
		case errors.Is(err, notify.ErrNotFound):
			return echo.NewHTTPError(http.StatusNotFound, "")
		case err != nil:
			return err
		}
		if back == "/account" {
			return c.Redirect(http.StatusSeeOther, "/account")
		}
		okq := "followed"
		if !following {
			okq = "unfollowed"
		}
		return c.Redirect(http.StatusSeeOther, back+"?ok="+okq)
	}, mw...)
	e.POST("/account/notifications/opt-in", func(c *echo.Context) error {
		s, ok := viewerSession(c, d)
		if !ok {
			return c.Redirect(http.StatusSeeOther, "/account/login")
		}
		ctx, cancel := context.WithTimeout(c.Request().Context(), 3*time.Second)
		defer cancel()
		if err := d.Follows.OptIn(ctx, s.UserID); err != nil {
			return err
		}
		return c.Redirect(http.StatusSeeOther, "/account")
	}, mw...)
	// Ссылка из письма: без CSRF и same-origin (RFC 8058), вне возрастного барьера.
	e.GET(UnsubPath, func(c *echo.Context) error {
		return showUnsub(c, d, http.StatusOK, unsubFromRequest(c), false)
	}, noStore)
	e.POST(UnsubPath, func(c *echo.Context) error {
		tok := unsubFromRequest(c)
		unfollow := c.FormValue("unfollow") == "1"
		ctx, cancel := context.WithTimeout(c.Request().Context(), 3*time.Second)
		defer cancel()
		ok, _, _, err := d.Follows.Unsubscribe(ctx, tok, unfollow)
		if err != nil {
			slog.Error("unsubscribe", "err", err)
			return err
		}
		if !ok {
			return showUnsub(c, d, http.StatusNotFound, tok, false)
		}
		return showUnsub(c, d, http.StatusOK, tok, true)
	}, noStore)
}

func unsubFromRequest(c *echo.Context) string {
	t := strings.TrimSpace(c.QueryParam("t"))
	if t == "" {
		t = strings.TrimSpace(c.FormValue("t"))
	}
	return t
}

func showUnsub(c *echo.Context, d Deps, code int, tok string, done bool) error {
	u := view.AccountUnsubscribe{Token: tok, Done: done}
	if !done {
		ctx, cancel := context.WithTimeout(c.Request().Context(), 3*time.Second)
		defer cancel()
		ok, title, slug, err := d.Follows.UnsubLookup(ctx, tok, i18n.LangFrom(c.Request().Context()))
		if err != nil {
			return err
		}
		if !ok {
			u.Invalid = true
			if code == http.StatusOK {
				code = http.StatusNotFound
			}
		} else {
			u.Title, u.Slug = title, slug
		}
	}
	return render(c, code, templates.AccountUnsubscribe(view.Page{Title: lt(c, "page.unsubscribe"), Flags: ViewFlags(d.Flags)}, u))
}

func fillTitleFollow(c *echo.Context, d Deps, vf view.Flags, a *view.AnimePage) {
	if !followsOn(vf, d) {
		return
	}
	a.Follow.On = true
	a.Follow.LoginURL = "/account/login?" + url.Values{"next": {"/anime/" + a.Slug}}.Encode()
	switch c.QueryParam("ok") {
	case "followed":
		a.Follow.Notice = lt(c, "notice.followed")
	case "unfollowed":
		a.Follow.Notice = lt(c, "notice.unfollowed")
	}
	s, ok := viewerSession(c, d)
	if !ok {
		a.Follow.Guest = true
		return
	}
	a.Follow.CSRF = viewerCSRFToken(c)
	a.Follow.Confirmed = s.Confirmed
	ctx, cancel := context.WithTimeout(c.Request().Context(), 3*time.Second)
	defer cancel()
	on, err := d.Follows.Followed(ctx, s.UserID, a.ID)
	if err != nil {
		slog.Error("title follow", "err", err)
		return
	}
	a.Follow.Following = on
}

func fillAccountFollows(c *echo.Context, d Deps, vf view.Flags, userID int64, h *view.AccountHome) error {
	if !followsOn(vf, d) {
		return nil
	}
	ctx, cancel := context.WithTimeout(c.Request().Context(), 3*time.Second)
	defer cancel()
	opted, _, err := d.Follows.Prefs(ctx, userID)
	if err != nil {
		return err
	}
	h.NotifyOptedOut = opted
	list, err := d.Follows.ListFollows(ctx, userID, i18n.LangFrom(c.Request().Context()))
	if err != nil {
		return err
	}
	h.Follows = list
	return nil
}
