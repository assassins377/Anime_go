package server

import (
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/labstack/echo/v5"
	"github.com/labstack/echo/v5/middleware"

	"goanime/web/templates"
	"goanime/web/view"
)

// Возрастной барьер по ADR 0001: декларативное подтверждение 18+, cookie ~30 дней.
const (
	AgeCookie    = "age_ok"
	ageCookieVal = "v1"
	AgeMaxAge    = 30 * 24 * time.Hour
	csrfCookie   = "_csrf"
)

// Пути вне барьера: служебные, статика, сама форма и юридические страницы.
var ageExempt = []string{"/livez", "/readyz", "/static/", "/age", "/lang", "/help", "/privacy", "/terms", "/robots.txt", "/sitemap.xml",
	// PWA: манифест, SW и офлайн-страница должны открываться без cookie, иначе установка и fallback зациклятся (ADR 0048).
	"/sw.js", "/manifest.webmanifest", "/offline",
	// Ссылки из писем: только переносят токен в cookie и отправляют на форму (она уже за барьером).
	"/account/invite", "/account/reset", "/account/confirm", "/account/notifications/unsubscribe"}

func ageExemptPath(p string) bool {
	for _, x := range ageExempt {
		if p == x || (strings.HasSuffix(x, "/") && strings.HasPrefix(p, x)) {
			return true
		}
	}
	return false
}

func ageConfirmed(c *echo.Context) bool {
	ck, err := c.Cookie(AgeCookie)
	return err == nil && ck.Value == ageCookieVal
}

// SafeNext принимает только локальный путь ("/..."), иначе "/". Защищает от open redirect.
func SafeNext(next string) string {
	if len(next) == 0 || len(next) > 512 || next[0] != '/' || strings.HasPrefix(next, "//") || strings.ContainsAny(next, "\\\r\n\t") {
		return "/"
	}
	u, err := url.Parse(next)
	if err != nil || u.Scheme != "" || u.Host != "" || u.User != nil || strings.HasPrefix(next, "/age") {
		return "/"
	}
	return next
}

// ageGate: без подтверждения GET/HEAD → 303 на /age?next=…, прочие методы → 403.
func ageGate(next echo.HandlerFunc) echo.HandlerFunc {
	return func(c *echo.Context) error {
		r := c.Request()
		if ageExemptPath(r.URL.Path) || ageConfirmed(c) {
			return next(c)
		}
		if r.Method != http.MethodGet { // HEAD уже переведён в GET (headAsGet)
			return echo.NewHTTPError(http.StatusForbidden, "")
		}
		c.Response().Header().Set("Cache-Control", "no-store")
		c.Response().Header().Add("Vary", "Cookie")
		// Закрытые ресурсы (/media/): загрузка картинкой → 403, переход в браузере → 303 на /age.
		if strings.HasPrefix(r.URL.Path, "/media/") && !isNavigation(r) {
			return echo.NewHTTPError(http.StatusForbidden, "")
		}
		return c.Redirect(http.StatusSeeOther, "/age?next="+url.QueryEscape(SafeNext(r.URL.RequestURI())))
	}
}

func registerAge(e *echo.Echo, vf view.Flags, secure bool) {
	csrf := middleware.CSRFWithConfig(middleware.CSRFConfig{
		TokenLookup:    "form:_csrf",
		CookieName:     csrfCookie,
		CookiePath:     "/age",
		CookieHTTPOnly: true,
		CookieSecure:   secure,
		CookieSameSite: http.SameSiteStrictMode,
		CookieMaxAge:   3600,
		ErrorHandler: func(c *echo.Context, err error) error {
			return echo.NewHTTPError(http.StatusForbidden, "")
		},
	})
	show := func(c *echo.Context, nextURL string) error {
		tok, _ := c.Get(middleware.DefaultCSRFConfig.ContextKey).(string)
		c.Response().Header().Set("Cache-Control", "no-store")
		return render(c, http.StatusOK, templates.Age(view.Page{Title: lt(c, "page.age"), Flags: vf, Description: lt(c, "meta.age")}, view.AgePage{Next: nextURL, CSRF: tok}))
	}
	e.GET("/age", func(c *echo.Context) error {
		return show(c, SafeNext(c.QueryParam("next")))
	}, csrf)
	e.POST("/age", func(c *echo.Context) error {
		nextURL := SafeNext(c.FormValue("next"))
		if c.FormValue("confirm") != "yes" {
			return show(c, nextURL)
		}
		c.SetCookie(&http.Cookie{
			Name: AgeCookie, Value: ageCookieVal, Path: "/", MaxAge: int(AgeMaxAge.Seconds()),
			HttpOnly: true, Secure: secure, SameSite: http.SameSiteLaxMode,
		})
		return c.Redirect(http.StatusSeeOther, nextURL)
	}, csrf)
}
