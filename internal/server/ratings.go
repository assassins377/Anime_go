package server

// Оценки тайтлов (L4, флаг ratings; ADR 0031). Маршрут записи регистрируется только при включённом
// флаге и аккаунтах зрителей; при выключенном флаге его нет (404), блока на страницах тоже нет.

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"time"

	"github.com/labstack/echo/v5"

	"goanime/internal/catalog"
	"goanime/internal/ratelimit"
	"goanime/internal/rating"
	"goanime/internal/viewer"
	"goanime/web/view"
)

// ViewerRatings — оценки зрителя (реализует viewer.Service). Владелец — только из токена сессии.
type ViewerRatings interface {
	RateAnime(ctx context.Context, tok, slug string, score int, country string) error
	AnimeRating(ctx context.Context, tok string, animeID int64, country string) (mine int, allowed bool, err error)
}

// RatingsPrefix — POST /account/ratings/<slug>: поставить, изменить (score=1…5) или снять (score=0) оценку.
// Под /account, потому что там живёт CSRF-cookie форм зрителя (Path=/account).
const RatingsPrefix = "/account/ratings/"

// Лимит записи оценок на зрителя: в среднем одна в 3 с, запас 10 (ADR 0031).
const (
	ratingRPS   = 1.0 / 3
	ratingBurst = 10
	ratingKeys  = 10000
)

func ratingsOn(vf view.Flags, d Deps) bool {
	return vf.Ratings && d.Ratings != nil && d.Viewers != nil && d.Admin != nil
}

// registerRatings — запись оценки. mw — общий набор /account (no-store, Origin/Fetch Metadata, CSRF).
func registerRatings(e *echo.Echo, vf view.Flags, d Deps, mw []echo.MiddlewareFunc) {
	if !ratingsOn(vf, d) {
		return
	}
	lim := d.RatingLimiter
	if lim == nil {
		lim = ratelimit.New(ratingRPS, ratingBurst, ratingKeys, nil)
	}
	e.POST(RatingsPrefix+":slug", func(c *echo.Context) error {
		slug := c.Param("slug")
		if !catalog.ValidAnimeSlug(slug) {
			return echo.NewHTTPError(http.StatusNotFound, "")
		}
		back := "/anime/" + slug
		login := "/account/login?" + url.Values{"next": {back}}.Encode()
		s, ok := viewerSession(c, d)
		if !ok {
			return c.Redirect(http.StatusSeeOther, login)
		}
		// Как просмотр HLS: неподтверждённый адрес — не оценивает.
		if !s.Confirmed {
			return echo.NewHTTPError(http.StatusForbidden, "")
		}
		if ok, wait := lim.Allow(fmt.Sprintf("r:%d", s.UserID)); !ok {
			c.Response().Header().Set("Retry-After", ratelimit.RetryAfterSeconds(wait))
			return echo.NewHTTPError(http.StatusTooManyRequests, "")
		}
		score, ok := catalog.ParseIntStrict(c.FormValue("score"), 0, rating.Max)
		if !ok {
			return echo.NewHTTPError(http.StatusBadRequest, "")
		}
		ctx, cancel := context.WithTimeout(c.Request().Context(), 3*time.Second)
		defer cancel()
		switch err := d.Ratings.RateAnime(ctx, viewerToken(c, d), slug, score, viewerCountry(c.Request(), d)); {
		case errors.Is(err, viewer.ErrNotFound):
			// Нет тайтла, снят с публикации или недоступен в стране зрителя — один ответ.
			return echo.NewHTTPError(http.StatusNotFound, "")
		case errors.Is(err, viewer.ErrScore):
			return echo.NewHTTPError(http.StatusBadRequest, "")
		case errors.Is(err, viewer.ErrUnconfirmed), errors.Is(err, viewer.ErrRatingRestricted):
			return echo.NewHTTPError(http.StatusForbidden, "")
		case errors.Is(err, viewer.ErrNoSession):
			return c.Redirect(http.StatusSeeOther, login)
		case err != nil:
			return err
		}
		return c.Redirect(http.StatusSeeOther, back+"#rating")
	}, mw...)
}

// ratingFor — личная часть блока «Оценка» на странице тайтла. Для вошедшего страница не кэшируется
// общими кэшами (своя оценка и токен формы).
func ratingFor(c *echo.Context, d Deps, a *view.AnimePage) {
	b := &a.Rating
	b.State = view.RatingGuest
	b.Action = RatingsPrefix + a.Slug
	if d.Ratings == nil || d.Viewers == nil || d.Admin == nil {
		return
	}
	s, ok := viewerSession(c, d)
	if !ok {
		b.Login = loginURL(c)
		return
	}
	h := c.Response().Header()
	h.Set("Cache-Control", "private, no-store")
	h.Add("Vary", "Cookie")
	if !s.Confirmed {
		b.State = view.RatingUnconfirmed
		return
	}
	ctx, cancel := context.WithTimeout(c.Request().Context(), 3*time.Second)
	defer cancel()
	mine, allowed, err := d.Ratings.AnimeRating(ctx, viewerToken(c, d), a.ID, viewerCountry(c.Request(), d))
	if err != nil {
		if !errors.Is(err, viewer.ErrNotFound) && !errors.Is(err, viewer.ErrNoSession) {
			slog.Error("anime: rating state", "err", err)
		}
		b.State = view.RatingUnavailable
		return
	}
	b.Mine, b.CSRF = mine, viewerCSRFToken(c)
	if d.Moderation != nil {
		if muted, merr := d.Moderation.Has(ctx, s.UserID, "ratings"); merr == nil && muted {
			allowed = false
		}
	}
	if allowed {
		b.State = view.RatingCan
	} else {
		b.State = view.RatingUnavailable
	}
}
