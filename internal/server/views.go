package server

import (
	"context"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/labstack/echo/v5"

	"goanime/internal/ratelimit"
	"goanime/internal/trending"
)

const viewHeader = "X-HP-View"

// registerViews — POST /views/{id} (маяк player.js). Регистрируется только при флаге trending_auto.
func registerViews(e *echo.Echo, d Deps) {
	if !d.Flags.Enabled("trending_auto") {
		return
	}
	e.POST("/views/:episode", func(c *echo.Context) error {
		h := c.Response().Header()
		h.Set("Cache-Control", "no-store")
		h.Set("X-Robots-Tag", "noindex, nofollow")
		req := c.Request()
		if !strictSameOrigin(req, d.BaseURL) || req.Header.Get(viewHeader) != "1" {
			return echo.NewHTTPError(http.StatusForbidden, "")
		}
		id, err := strconv.ParseInt(c.Param("episode"), 10, 64)
		if err != nil || id <= 0 || strconv.FormatInt(id, 10) != c.Param("episode") {
			return echo.NewHTTPError(http.StatusNotFound, "")
		}
		// Персонал, гости, пустой ключ или явный бот: 204 без записи.
		if staffSessionPresent(c, d) || len(d.ViewKey) != trending.KeySize || d.Views == nil {
			return c.NoContent(http.StatusNoContent)
		}
		if strings.TrimSpace(req.UserAgent()) == "" {
			return c.NoContent(http.StatusNoContent)
		}
		s, ok := viewerSession(c, d)
		if !ok || !s.Confirmed {
			return c.NoContent(http.StatusNoContent)
		}
		if l := d.ViewLimiter; l != nil {
			key := ratelimit.ClientIP(req, d.TrustLoopbackProxy)
			if ok, wait := l.Allow("v:" + key); !ok {
				h.Set("Retry-After", ratelimit.RetryAfterSeconds(wait))
				return echo.NewHTTPError(http.StatusTooManyRequests, "")
			}
		}
		hash := trending.Hash(d.ViewKey, trending.TodayUTC(), s.UserID)
		if len(hash) != trending.KeySize {
			return c.NoContent(http.StatusNoContent)
		}
		ctx, cancel := context.WithTimeout(req.Context(), 3*time.Second)
		defer cancel()
		playable, _, err := d.Views.Record(ctx, id, viewerCountry(req, d), hash)
		if err != nil {
			return err
		}
		if !playable {
			return echo.NewHTTPError(http.StatusNotFound, "")
		}
		return c.NoContent(http.StatusNoContent)
	})
}

// staffSessionPresent — действующая сессия администратора с MFA (просмотры персонала не считаются).
func staffSessionPresent(c *echo.Context, d Deps) bool {
	if d.Admin == nil {
		return false
	}
	ck, err := c.Cookie(adminCookieName(d.SecureCookies))
	if err != nil || ck.Value == "" {
		return false
	}
	ctx, cancel := context.WithTimeout(c.Request().Context(), 3*time.Second)
	defer cancel()
	s, err := d.Admin.Session(ctx, ck.Value)
	return err == nil && s.MFA && s.HasTOTP
}
