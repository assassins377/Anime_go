package server

import (
	"context"
	"net/http"
	"strings"

	"github.com/labstack/echo/v5"

	"goanime/internal/i18n"
	"goanime/web/view"
)

// langAware: язык из cookie (если флаг включён) в контекст запроса и Vary: Cookie
// на ответах, где язык или возрастной барьер зависят от cookie.
func langAware(enabled, content bool) echo.MiddlewareFunc {
	return func(next echo.HandlerFunc) echo.HandlerFunc {
		return func(c *echo.Context) error {
			r := c.Request()
			lang := i18n.FromRequest(r, enabled)
			path := i18n.SafeNext(r.URL.RequestURI())
			ctx := i18n.With(r.Context(), lang, path)
			ctx = i18n.WithContent(ctx, content)
			if enabled {
				if _, ok := i18n.ReadCookie(r); ok {
					ctx = i18n.WithExplicit(ctx, true)
				}
			}
			c.SetRequest(r.WithContext(ctx))
			p := r.URL.Path
			if !strings.HasPrefix(p, "/static/") && p != "/livez" && p != "/readyz" && p != "/robots.txt" && p != "/sitemap.xml" {
				addVaryCookie(c)
			}
			return next(c)
		}
	}
}

func addVaryCookie(c *echo.Context) {
	h := c.Response().Header()
	for _, v := range h.Values("Vary") {
		if strings.Contains(v, "Cookie") {
			return
		}
	}
	h.Add("Vary", "Cookie")
}

func registerLang(e *echo.Echo, vf view.Flags, d Deps) {
	h := func(c *echo.Context) error {
		next := i18n.SafeNext(c.FormValue("next"))
		if next == "/" {
			if q := c.QueryParam("next"); q != "" {
				next = i18n.SafeNext(q)
			}
		}
		lang := i18n.Parse(c.FormValue("lang"))
		if c.FormValue("lang") == "" {
			lang = i18n.Parse(c.QueryParam("lang"))
		}
		if vf.I18nEN && (c.FormValue("lang") != "" || c.QueryParam("lang") != "") {
			c.SetCookie(i18n.Cookie(lang, d.SecureCookies))
			if setter, ok := d.Viewers.(interface {
				SetLocale(ctx context.Context, userID int64, lang string) error
			}); ok {
				if s, ok := viewerSession(c, d); ok {
					ctx, cancel := context.WithTimeout(c.Request().Context(), d.QueryTimeout)
					_ = setter.SetLocale(ctx, s.UserID, string(lang))
					cancel()
				}
			}
		}
		h := c.Response().Header()
		h.Set("Cache-Control", "no-store")
		h.Set("X-Robots-Tag", "noindex")
		addVaryCookie(c)
		return c.Redirect(http.StatusSeeOther, next)
	}
	e.GET("/lang", h)
	e.POST("/lang", h)
}

func lt(c *echo.Context, key string, args ...any) string {
	return i18n.T(c.Request().Context(), key, args...)
}
