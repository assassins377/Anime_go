package server

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"time"

	"github.com/labstack/echo/v4"
	"github.com/labstack/echo/v4/middleware"

	"goanime/internal/auth"
	"goanime/internal/ratelimit"
	"goanime/web/templates"
	"goanime/web/view"
)

// AdminAuth — вход администратора (реализует auth.Service). nil в Deps — маршруты /login, /logout,
// /admin не регистрируются (APP_ADMIN выключен; ADR 0005).
type AdminAuth interface {
	Login(ctx context.Context, username, password, ipKey string) (string, error)
	Session(ctx context.Context, tok string) (auth.Session, error)
	Logout(ctx context.Context, tok string) error
}

const (
	adminCookieSecure = "__Host-hp_admin" // __Host-: Secure, Path=/, без Domain — браузер это требует
	adminCookieDev    = "hp_admin"
	adminCSRFCookie   = "_csrf_admin"
	loginFailMsg      = "Неверное имя пользователя или пароль."
	loginThrottledMsg = "Слишком много попыток входа. Попробуйте позже."
)

func adminCookieName(secure bool) string {
	if secure {
		return adminCookieSecure
	}
	return adminCookieDev
}

// ipKey — ключ ограничения частоты: IPv4 целиком, IPv6 — подсеть /64.
func ipKey(r *http.Request, trustProxy bool) string {
	s := ratelimit.ClientIP(r, trustProxy)
	ip := net.ParseIP(s)
	if ip == nil {
		return "unknown"
	}
	if ip.To4() == nil {
		return (&net.IPNet{IP: ip.Mask(net.CIDRMask(64, 128)), Mask: net.CIDRMask(64, 128)}).String()
	}
	return ip.String()
}

// sameOrigin — для изменяющих запросов: Fetch Metadata (Sec-Fetch-Site) и Origin должны указывать
// на этот сайт. Отсутствие заголовков (старые клиенты) не блокирует — остаётся CSRF-токен.
func sameOrigin(baseURL string) echo.MiddlewareFunc {
	base, _ := url.Parse(baseURL)
	return func(next echo.HandlerFunc) echo.HandlerFunc {
		return func(c echo.Context) error {
			r := c.Request()
			if r.Method == http.MethodGet {
				return next(c)
			}
			if s := r.Header.Get("Sec-Fetch-Site"); s != "" && s != "same-origin" && s != "none" {
				return echo.NewHTTPError(http.StatusForbidden)
			}
			if o := r.Header.Get("Origin"); o != "" {
				u, err := url.Parse(o)
				if err != nil || u.Host == "" || (u.Host != r.Host && (base == nil || u.Scheme+"://"+u.Host != base.Scheme+"://"+base.Host)) {
					return echo.NewHTTPError(http.StatusForbidden)
				}
			}
			return next(c)
		}
	}
}

func noStore(next echo.HandlerFunc) echo.HandlerFunc {
	return func(c echo.Context) error {
		h := c.Response().Header()
		h.Set("Cache-Control", "no-store")
		h.Set("X-Robots-Tag", "noindex, nofollow")
		return next(c)
	}
}

func registerAdmin(e *echo.Echo, vf view.Flags, d Deps) {
	a := d.Admin
	if a == nil {
		return
	}
	secure := d.SecureCookies
	name := adminCookieName(secure)
	csrf := middleware.CSRFWithConfig(middleware.CSRFConfig{
		TokenLookup:    "form:_csrf",
		CookieName:     adminCSRFCookie,
		CookiePath:     "/",
		CookieHTTPOnly: true,
		CookieSecure:   secure,
		CookieSameSite: http.SameSiteStrictMode,
		CookieMaxAge:   3600,
		ErrorHandler: func(error, echo.Context) error {
			return echo.NewHTTPError(http.StatusForbidden)
		},
	})
	setCookie := func(c echo.Context, v string, maxAge int) {
		c.SetCookie(&http.Cookie{Name: name, Value: v, Path: "/", MaxAge: maxAge, HttpOnly: true, Secure: secure, SameSite: http.SameSiteLaxMode})
	}
	token := func(c echo.Context) string {
		if ck, err := c.Cookie(name); err == nil {
			return ck.Value
		}
		return ""
	}
	csrfTok := func(c echo.Context) string {
		t, _ := c.Get(middleware.DefaultCSRFConfig.ContextKey).(string)
		return t
	}
	timeout := func(c echo.Context) (context.Context, context.CancelFunc) {
		return context.WithTimeout(c.Request().Context(), 5*time.Second)
	}
	session := func(c echo.Context) (auth.Session, bool, error) {
		tok := token(c)
		if tok == "" {
			return auth.Session{}, false, nil
		}
		ctx, cancel := timeout(c)
		defer cancel()
		s, err := a.Session(ctx, tok)
		if errors.Is(err, auth.ErrNoSession) {
			setCookie(c, "", -1)
			return auth.Session{}, false, nil
		}
		return s, err == nil, err
	}
	page := view.Page{Title: "Вход", Flags: vf}
	showLogin := func(c echo.Context, code int, msg, user string) error {
		return render(c, code, templates.Login(page, view.LoginPage{CSRF: csrfTok(c), Error: msg, Username: user}))
	}
	// Middleware на каждом маршруте (не Group: группа с middleware перехватила бы 404 всего сайта).
	mw := []echo.MiddlewareFunc{noStore, sameOrigin(d.BaseURL), csrf}
	e.GET("/login", func(c echo.Context) error {
		if _, ok, err := session(c); err != nil {
			return err
		} else if ok {
			return c.Redirect(http.StatusSeeOther, "/admin")
		}
		return showLogin(c, http.StatusOK, "", "")
	}, mw...)
	e.POST("/login", func(c echo.Context) error {
		user, pass := c.FormValue("username"), c.FormValue("password")
		if len(user) > 64 {
			user = user[:64]
		}
		ctx, cancel := timeout(c)
		defer cancel()
		ip := ipKey(c.Request(), d.TrustLoopbackProxy)
		tok, err := a.Login(ctx, user, pass, ip)
		switch {
		case errors.Is(err, auth.ErrThrottled):
			slog.Warn("admin login throttled", "ip", ip)
			c.Response().Header().Set("Retry-After", "900")
			return showLogin(c, http.StatusTooManyRequests, loginThrottledMsg, "")
		case errors.Is(err, auth.ErrInvalid):
			slog.Warn("admin login failed", "ip", ip)
			return showLogin(c, http.StatusUnauthorized, loginFailMsg, user)
		case err != nil:
			return err
		}
		// Ротация: прежняя сессия из cookie (если была) отзывается, выдаётся новый токен.
		if old := token(c); old != "" {
			_ = a.Logout(ctx, old)
		}
		setCookie(c, tok, 0)
		slog.Info("admin login ok", "ip", ip)
		return c.Redirect(http.StatusSeeOther, "/admin")
	}, mw...)
	e.POST("/logout", func(c echo.Context) error {
		ctx, cancel := timeout(c)
		defer cancel()
		if err := a.Logout(ctx, token(c)); err != nil {
			return err
		}
		setCookie(c, "", -1)
		return c.Redirect(http.StatusSeeOther, "/login")
	}, mw...)
	e.GET("/admin", func(c echo.Context) error {
		s, ok, err := session(c)
		if err != nil {
			return err
		}
		if !ok {
			return c.Redirect(http.StatusSeeOther, "/login")
		}
		return render(c, http.StatusOK, templates.AdminHome(view.Page{Title: "Админка", Flags: vf}, view.AdminHome{Username: s.Username, CSRF: csrfTok(c)}))
	}, mw...)
}
