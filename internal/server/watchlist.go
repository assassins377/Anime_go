package server

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/labstack/echo/v5"

	"goanime/internal/catalog"
	"goanime/internal/ratelimit"
	"goanime/internal/watchlist"
	"goanime/web/templates"
	"goanime/web/view"
)

// Watchlist — список «Буду смотреть» (ADR 0080).
type Watchlist interface {
	Toggle(ctx context.Context, userID int64, slug string) (on bool, err error)
	OnList(ctx context.Context, userID, animeID int64) (bool, error)
	List(ctx context.Context, userID int64, country string, beforeID int64, lim int32) (items []watchlist.Item, next int64, err error)
	ListPublic(ctx context.Context, publicID, country string, beforeID int64, lim int32) (items []watchlist.Item, next int64, err error)
	PublicPref(ctx context.Context, userID int64) (bool, error)
	SetPublic(ctx context.Context, userID int64, on bool) error
}

const (
	watchlistRPS   = 1
	watchlistBurst = 10
	watchlistKeys  = 10000
)

func watchlistOn(vf view.Flags, d Deps) bool {
	return vf.Watchlist && d.Watchlist != nil && d.Viewers != nil && d.Admin != nil
}

func registerWatchlist(e *echo.Echo, vf view.Flags, d Deps, mw []echo.MiddlewareFunc) {
	if !watchlistOn(vf, d) {
		return
	}
	lim := ratelimit.New(watchlistRPS, watchlistBurst, watchlistKeys, nil)
	e.GET("/account/watchlist", func(c *echo.Context) error {
		s, ok := viewerSession(c, d)
		if !ok {
			return c.Redirect(http.StatusSeeOther, "/account/login?next=%2Faccount%2Fwatchlist")
		}
		notice := ""
		switch c.QueryParam("ok") {
		case "watchlisted":
			notice = lt(c, "notice.watchlisted")
		case "unwatchlisted":
			notice = lt(c, "notice.unwatchlisted")
		case "watching":
			notice = lt(c, "notice.watchlist_watching")
		case "privacy":
			notice = lt(c, "account.watchlist_privacy_saved")
		}
		return showAccountWatchlist(c, d, vf, s.UserID, notice)
	}, mw...)
	// privacy раньше :slug, иначе slug=privacy перехватит POST настройки.
	e.POST("/account/watchlist/privacy", func(c *echo.Context) error {
		s, ok := viewerSession(c, d)
		if !ok {
			return c.Redirect(http.StatusSeeOther, "/account/login?next=%2Faccount%2Fwatchlist")
		}
		if ok, wait := lim.Allow(fmt.Sprintf("wl:%d", s.UserID)); !ok {
			c.Response().Header().Set("Retry-After", ratelimit.RetryAfterSeconds(wait))
			return echo.NewHTTPError(http.StatusTooManyRequests, "")
		}
		ctx, cancel := context.WithTimeout(c.Request().Context(), 3*time.Second)
		defer cancel()
		if err := d.Watchlist.SetPublic(ctx, s.UserID, c.FormValue("public") == "1"); err != nil {
			return err
		}
		back := "/account/watchlist?ok=privacy"
		if c.FormValue("from") == "account" {
			back = "/account?ok=wl_privacy"
		}
		return c.Redirect(http.StatusSeeOther, back)
	}, mw...)
	e.POST("/account/watchlist/:slug", func(c *echo.Context) error {
		slug := c.Param("slug")
		if !catalog.ValidAnimeSlug(slug) {
			return echo.NewHTTPError(http.StatusNotFound, "")
		}
		back := "/anime/" + slug
		from := c.FormValue("from")
		if from == "list" {
			back = "/account/watchlist"
		}
		login := "/account/login?" + url.Values{"next": {"/anime/" + slug}}.Encode()
		s, ok := viewerSession(c, d)
		if !ok {
			return c.Redirect(http.StatusSeeOther, login)
		}
		if ok, wait := lim.Allow(fmt.Sprintf("wl:%d", s.UserID)); !ok {
			c.Response().Header().Set("Retry-After", ratelimit.RetryAfterSeconds(wait))
			return echo.NewHTTPError(http.StatusTooManyRequests, "")
		}
		ctx, cancel := context.WithTimeout(c.Request().Context(), 3*time.Second)
		defer cancel()
		on, err := d.Watchlist.Toggle(ctx, s.UserID, slug)
		switch {
		case errors.Is(err, watchlist.ErrNotFound):
			return echo.NewHTTPError(http.StatusNotFound, "")
		case errors.Is(err, watchlist.ErrAlreadyWatching):
			if from == "list" {
				return c.Redirect(http.StatusSeeOther, "/account/watchlist?ok=watching")
			}
			return c.Redirect(http.StatusSeeOther, back+"?ok=watching")
		case err != nil:
			return err
		}
		okq := "watchlisted"
		if !on {
			okq = "unwatchlisted"
		}
		if from == "list" {
			return c.Redirect(http.StatusSeeOther, "/account/watchlist?ok="+okq)
		}
		return c.Redirect(http.StatusSeeOther, back+"?ok="+okq)
	}, mw...)
}

func showAccountWatchlist(c *echo.Context, d Deps, vf view.Flags, userID int64, notice string) error {
	ctx, cancel := context.WithTimeout(c.Request().Context(), 3*time.Second)
	defer cancel()
	before := parseWatchlistBefore(c.QueryParam("before"))
	items, next, err := d.Watchlist.List(ctx, userID, viewerCountry(c.Request(), d), before, watchlist.PageSize)
	if err != nil {
		return err
	}
	pub := false
	if p, err := d.Watchlist.PublicPref(ctx, userID); err != nil {
		slog.Error("watchlist pref", "err", err)
	} else {
		pub = p
	}
	cards := make([]view.Card, 0, len(items))
	for _, it := range items {
		cards = append(cards, it.Card)
	}
	nextURL := ""
	if next > 0 {
		nextURL = "/account/watchlist?before=" + strconv.FormatInt(next, 10)
	}
	pg := view.Page{Title: lt(c, "page.watchlist"), Flags: vf}
	return render(c, http.StatusOK, templates.AccountWatchlistPage(pg, view.AccountWatchlist{
		CSRF:            viewerCSRFToken(c),
		Notice:          notice,
		Items:           cards,
		NextURL:         nextURL,
		WatchlistPublic: pub,
		CanPublish:      vf.PublicProfiles,
	}))
}

func fillTitleWatchlist(c *echo.Context, d Deps, vf view.Flags, a *view.AnimePage) {
	if !watchlistOn(vf, d) {
		return
	}
	a.Watchlist.On = true
	a.Watchlist.LoginURL = "/account/login?" + url.Values{"next": {"/anime/" + a.Slug}}.Encode()
	switch c.QueryParam("ok") {
	case "watchlisted":
		a.Watchlist.Notice = lt(c, "notice.watchlisted")
	case "unwatchlisted":
		a.Watchlist.Notice = lt(c, "notice.unwatchlisted")
	case "watching":
		a.Watchlist.Notice = lt(c, "notice.watchlist_watching")
	}
	s, ok := viewerSession(c, d)
	if !ok {
		a.Watchlist.Guest = true
		return
	}
	a.Watchlist.CSRF = viewerCSRFToken(c)
	ctx, cancel := context.WithTimeout(c.Request().Context(), 3*time.Second)
	defer cancel()
	on, err := d.Watchlist.OnList(ctx, s.UserID, a.ID)
	if err != nil {
		slog.Error("title watchlist", "err", err)
		return
	}
	a.Watchlist.OnList = on
}

func fillPublicWatchlist(c *echo.Context, d Deps, vf view.Flags, publicID string, show bool, m *view.PublicProfile) {
	if !show || !watchlistOn(vf, d) {
		return
	}
	m.ShowWatchlist = true
	ctx, cancel := context.WithTimeout(c.Request().Context(), 3*time.Second)
	defer cancel()
	before := parseWatchlistBefore(c.QueryParam("watchlist_before"))
	items, next, err := d.Watchlist.ListPublic(ctx, publicID, viewerCountry(c.Request(), d), before, watchlist.PageSize)
	if err != nil {
		slog.Error("public watchlist", "err", err)
		return
	}
	m.Watchlist = make([]view.Card, 0, len(items))
	for _, it := range items {
		m.Watchlist = append(m.Watchlist, it.Card)
	}
	if next > 0 {
		m.WatchlistNext = "/u/" + publicID + "?watchlist_before=" + strconv.FormatInt(next, 10)
	}
}

func parseWatchlistBefore(s string) int64 {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0
	}
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil || n <= 0 {
		return 0
	}
	return n
}
