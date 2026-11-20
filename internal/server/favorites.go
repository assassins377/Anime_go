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
	"goanime/internal/favorite"
	"goanime/internal/ratelimit"
	"goanime/web/templates"
	"goanime/web/view"
)

// Favorites — избранное зрителя (ADR 0056).
type Favorites interface {
	Toggle(ctx context.Context, userID int64, slug string) (on bool, err error)
	Favorited(ctx context.Context, userID, animeID int64) (bool, error)
	List(ctx context.Context, userID int64, country string, beforeID int64, lim int32) (items []favorite.Item, next int64, err error)
	ListPublic(ctx context.Context, publicID, country string, beforeID int64, lim int32) (items []favorite.Item, next int64, err error)
	PublicPref(ctx context.Context, userID int64) (bool, error)
	SetPublic(ctx context.Context, userID int64, on bool) error
}

const (
	favoriteRPS   = 1
	favoriteBurst = 10
	favoriteKeys  = 10000
)

func favoritesOn(vf view.Flags, d Deps) bool {
	return vf.Favorites && d.Favorites != nil && d.Viewers != nil && d.Admin != nil
}

func registerFavorites(e *echo.Echo, vf view.Flags, d Deps, mw []echo.MiddlewareFunc) {
	if !favoritesOn(vf, d) {
		return
	}
	lim := ratelimit.New(favoriteRPS, favoriteBurst, favoriteKeys, nil)
	e.GET("/account/favorites", func(c *echo.Context) error {
		s, ok := viewerSession(c, d)
		if !ok {
			return c.Redirect(http.StatusSeeOther, "/account/login?next=%2Faccount%2Ffavorites")
		}
		notice := ""
		switch c.QueryParam("ok") {
		case "favorited":
			notice = lt(c, "notice.favorited")
		case "unfavorited":
			notice = lt(c, "notice.unfavorited")
		case "privacy":
			notice = lt(c, "account.favorites_privacy_saved")
		}
		return showAccountFavorites(c, d, vf, s.UserID, notice)
	}, mw...)
	// privacy раньше :slug, иначе slug=privacy перехватит POST настройки.
	e.POST("/account/favorites/privacy", func(c *echo.Context) error {
		s, ok := viewerSession(c, d)
		if !ok {
			return c.Redirect(http.StatusSeeOther, "/account/login?next=%2Faccount%2Ffavorites")
		}
		if ok, wait := lim.Allow(fmt.Sprintf("fv:%d", s.UserID)); !ok {
			c.Response().Header().Set("Retry-After", ratelimit.RetryAfterSeconds(wait))
			return echo.NewHTTPError(http.StatusTooManyRequests, "")
		}
		ctx, cancel := context.WithTimeout(c.Request().Context(), 3*time.Second)
		defer cancel()
		if err := d.Favorites.SetPublic(ctx, s.UserID, c.FormValue("public") == "1"); err != nil {
			return err
		}
		back := "/account/favorites?ok=privacy"
		if c.FormValue("from") == "account" {
			back = "/account?ok=fav_privacy"
		}
		return c.Redirect(http.StatusSeeOther, back)
	}, mw...)
	e.POST("/account/favorites/:slug", func(c *echo.Context) error {
		slug := c.Param("slug")
		if !catalog.ValidAnimeSlug(slug) {
			return echo.NewHTTPError(http.StatusNotFound, "")
		}
		back := "/anime/" + slug
		from := c.FormValue("from")
		if from == "list" {
			back = "/account/favorites"
		}
		login := "/account/login?" + url.Values{"next": {"/anime/" + slug}}.Encode()
		s, ok := viewerSession(c, d)
		if !ok {
			return c.Redirect(http.StatusSeeOther, login)
		}
		if ok, wait := lim.Allow(fmt.Sprintf("fv:%d", s.UserID)); !ok {
			c.Response().Header().Set("Retry-After", ratelimit.RetryAfterSeconds(wait))
			return echo.NewHTTPError(http.StatusTooManyRequests, "")
		}
		ctx, cancel := context.WithTimeout(c.Request().Context(), 3*time.Second)
		defer cancel()
		on, err := d.Favorites.Toggle(ctx, s.UserID, slug)
		switch {
		case errors.Is(err, favorite.ErrNotFound):
			return echo.NewHTTPError(http.StatusNotFound, "")
		case err != nil:
			return err
		}
		okq := "favorited"
		if !on {
			okq = "unfavorited"
		}
		if from == "list" {
			return c.Redirect(http.StatusSeeOther, "/account/favorites?ok="+okq)
		}
		return c.Redirect(http.StatusSeeOther, back+"?ok="+okq)
	}, mw...)
}

func showAccountFavorites(c *echo.Context, d Deps, vf view.Flags, userID int64, notice string) error {
	ctx, cancel := context.WithTimeout(c.Request().Context(), 3*time.Second)
	defer cancel()
	before := parseFavoriteBefore(c.QueryParam("before"))
	items, next, err := d.Favorites.List(ctx, userID, viewerCountry(c.Request(), d), before, favorite.PageSize)
	if err != nil {
		return err
	}
	pub := false
	if p, err := d.Favorites.PublicPref(ctx, userID); err != nil {
		slog.Error("favorites pref", "err", err)
	} else {
		pub = p
	}
	cards := make([]view.Card, 0, len(items))
	for _, it := range items {
		cards = append(cards, it.Card)
	}
	nextURL := ""
	if next > 0 {
		nextURL = "/account/favorites?before=" + strconv.FormatInt(next, 10)
	}
	pg := view.Page{Title: lt(c, "page.favorites"), Flags: vf}
	return render(c, http.StatusOK, templates.AccountFavoritesPage(pg, view.AccountFavorites{
		CSRF:            viewerCSRFToken(c),
		Notice:          notice,
		Items:           cards,
		NextURL:         nextURL,
		FavoritesPublic: pub,
		CanPublish:      vf.PublicProfiles,
	}))
}

func fillTitleFavorite(c *echo.Context, d Deps, vf view.Flags, a *view.AnimePage) {
	if !favoritesOn(vf, d) {
		return
	}
	a.Favorite.On = true
	a.Favorite.LoginURL = "/account/login?" + url.Values{"next": {"/anime/" + a.Slug}}.Encode()
	switch c.QueryParam("ok") {
	case "favorited":
		a.Favorite.Notice = lt(c, "notice.favorited")
	case "unfavorited":
		a.Favorite.Notice = lt(c, "notice.unfavorited")
	}
	s, ok := viewerSession(c, d)
	if !ok {
		a.Favorite.Guest = true
		return
	}
	a.Favorite.CSRF = viewerCSRFToken(c)
	ctx, cancel := context.WithTimeout(c.Request().Context(), 3*time.Second)
	defer cancel()
	on, err := d.Favorites.Favorited(ctx, s.UserID, a.ID)
	if err != nil {
		slog.Error("title favorite", "err", err)
		return
	}
	a.Favorite.OnList = on
}

func fillPublicFavorites(c *echo.Context, d Deps, vf view.Flags, publicID string, show bool, m *view.PublicProfile) {
	if !show || !favoritesOn(vf, d) {
		return
	}
	m.ShowFavorites = true
	ctx, cancel := context.WithTimeout(c.Request().Context(), 3*time.Second)
	defer cancel()
	before := parseFavoriteBefore(c.QueryParam("before"))
	items, next, err := d.Favorites.ListPublic(ctx, publicID, viewerCountry(c.Request(), d), before, favorite.PageSize)
	if err != nil {
		slog.Error("public favorites", "err", err)
		return
	}
	m.Favorites = make([]view.Card, 0, len(items))
	for _, it := range items {
		m.Favorites = append(m.Favorites, it.Card)
	}
	if next > 0 {
		m.FavoritesNext = "/u/" + publicID + "?before=" + strconv.FormatInt(next, 10)
	}
}

func parseFavoriteBefore(s string) int64 {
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
