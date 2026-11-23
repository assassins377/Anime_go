package server

import (
	"context"
	"net/http"
	"net/url"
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

// langOrigin — источник запроса смены языка (аудит 2026-11-23, Н8; ADR 0069).
// CSRF-токен здесь не годится: переключатель стоит на публично кэшируемых гостевых страницах,
// которые не несут Set-Cookie и токена. Поэтому — проверка происхождения:
// Sec-Fetch-Site → Origin → Referer. POST без признаков своего сайта отклоняется (fail-closed);
// GET меняет только cookie и не меняется, если он явно межсайтовый.
type langSource int

const (
	langSame langSource = iota
	langCross
	langUnknown
)

func langOrigin(r *http.Request, baseURL string) langSource {
	switch r.Header.Get("Sec-Fetch-Site") {
	case "same-origin", "none":
		return langSame
	case "same-site", "cross-site":
		return langCross
	}
	base, _ := url.Parse(baseURL)
	same := func(raw string) langSource {
		u, err := url.Parse(raw)
		if err != nil || u.Host == "" {
			return langCross
		}
		if u.Host == r.Host || (base != nil && base.Host != "" && u.Scheme+"://"+u.Host == base.Scheme+"://"+base.Host) {
			return langSame
		}
		return langCross
	}
	if o := r.Header.Get("Origin"); o != "" {
		if o == "null" {
			return langCross
		}
		return same(o)
	}
	if ref := r.Header.Get("Referer"); ref != "" {
		return same(ref)
	}
	return langUnknown
}

func registerLang(e *echo.Echo, vf view.Flags, d Deps) {
	h := func(c *echo.Context) error {
		src := langOrigin(c.Request(), d.BaseURL)
		post := c.Request().Method == http.MethodPost
		if post && src != langSame {
			return echo.NewHTTPError(http.StatusForbidden, "")
		}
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
		// Межсайтовый GET (ссылка или картинка с чужого сайта) ничего не меняет — только переход на next.
		if vf.I18nEN && src != langCross && (c.FormValue("lang") != "" || c.QueryParam("lang") != "") {
			c.SetCookie(i18n.Cookie(lang, d.SecureCookies))
			// Язык в аккаунте зрителя меняется только формой (POST, проверенный источник).
			if setter, ok := d.Viewers.(interface {
				SetLocale(ctx context.Context, userID int64, lang string) error
			}); ok && post {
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
