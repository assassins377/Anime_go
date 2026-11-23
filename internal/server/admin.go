package server

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"time"

	"github.com/labstack/echo/v5"
	"github.com/labstack/echo/v5/middleware"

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
	BeginEnroll(ctx context.Context, tok string) (auth.Enrollment, error)
	CompleteEnroll(ctx context.Context, tok, code string) (string, []string, error)
	VerifyMFA(ctx context.Context, tok, code string) (string, error)
	// Reauth — повторный ввод кода перед критическим действием (ADR 0007).
	Reauth(ctx context.Context, tok, code string) error
}

const (
	adminCookieSecure = "__Host-hp_admin" // __Host-: Secure, Path=/, без Domain — браузер это требует
	adminCookieDev    = "hp_admin"
	// Cookie привязки usernameless-вызова на /login (ADR 0062). __Host- требует Path=/ и Secure.
	passkeyLoginCookieSecure = "__Host-hp_admin_pk"
	passkeyLoginCookieDev    = "hp_admin_pk"
	adminCSRFCookie          = "_csrf_admin"
	loginFailMsg             = "Неверное имя пользователя или пароль."
	loginThrottledMsg        = "Слишком много попыток входа. Попробуйте позже."
	codeFailMsg              = "Неверный код."
	passkeyOnlyMsg           = "Для этой учётки вход только с ключом доступа. Если все ключи утеряны, обратитесь к администратору сервера."
)

func adminCookieName(secure bool) string {
	if secure {
		return adminCookieSecure
	}
	return adminCookieDev
}

func passkeyLoginCookieName(secure bool) string {
	if secure {
		return passkeyLoginCookieSecure
	}
	return passkeyLoginCookieDev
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
		return func(c *echo.Context) error {
			r := c.Request()
			if r.Method == http.MethodGet {
				return next(c)
			}
			if s := r.Header.Get("Sec-Fetch-Site"); s != "" && s != "same-origin" && s != "none" {
				return echo.NewHTTPError(http.StatusForbidden, "")
			}
			if o := r.Header.Get("Origin"); o != "" {
				u, err := url.Parse(o)
				if err != nil || u.Host == "" || (u.Host != r.Host && (base == nil || u.Scheme+"://"+u.Host != base.Scheme+"://"+base.Host)) {
					return echo.NewHTTPError(http.StatusForbidden, "")
				}
			}
			return next(c)
		}
	}
}

func noStore(next echo.HandlerFunc) echo.HandlerFunc {
	return func(c *echo.Context) error {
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
		ErrorHandler: func(c *echo.Context, err error) error {
			return echo.NewHTTPError(http.StatusForbidden, "")
		},
	})
	setCookie := func(c *echo.Context, v string, maxAge int) {
		c.SetCookie(&http.Cookie{Name: name, Value: v, Path: "/", MaxAge: maxAge, HttpOnly: true, Secure: secure, SameSite: http.SameSiteLaxMode})
	}
	token := func(c *echo.Context) string {
		if ck, err := c.Cookie(name); err == nil {
			return ck.Value
		}
		return ""
	}
	csrfTok := func(c *echo.Context) string {
		t, _ := c.Get(middleware.DefaultCSRFConfig.ContextKey).(string)
		return t
	}
	timeout := func(c *echo.Context) (context.Context, context.CancelFunc) {
		return context.WithTimeout(c.Request().Context(), 5*time.Second)
	}
	session := func(c *echo.Context) (auth.Session, bool, error) {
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
	passkeyLogin := d.Flags.Enabled("admin_passkey_login") && d.Passkeys != nil
	showLogin := func(c *echo.Context, code int, msg, user string) error {
		return render(c, code, templates.Login(page, view.LoginPage{CSRF: csrfTok(c), Error: msg, Username: user, PasskeyLogin: passkeyLogin}))
	}
	k := &adminKit{d: d, vf: vf, a: a, csrf: csrfTok, token: token, setCookie: setCookie, showLogin: showLogin, timeout: timeout}
	// Middleware на каждом маршруте (не Group: группа с middleware перехватила бы 404 всего сайта).
	mw := []echo.MiddlewareFunc{noStore, sameOrigin(d.BaseURL), csrf}
	e.GET("/login", func(c *echo.Context) error {
		if _, ok, err := session(c); err != nil {
			return err
		} else if ok {
			return c.Redirect(http.StatusSeeOther, "/admin")
		}
		return showLogin(c, http.StatusOK, "", "")
	}, mw...)
	e.POST("/login", func(c *echo.Context) error {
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
		k.logAuth(c, tok, "auth.login")
		return c.Redirect(http.StatusSeeOther, "/admin")
	}, mw...)
	e.POST("/logout", func(c *echo.Context) error {
		k.logAuth(c, token(c), "auth.logout")
		ctx, cancel := timeout(c)
		defer cancel()
		if err := a.Logout(ctx, token(c)); err != nil {
			return err
		}
		setCookie(c, "", -1)
		return c.Redirect(http.StatusSeeOther, "/login")
	}, mw...)
	// mfaStep — куда отправить сессию без второго фактора.
	mfaStep := func(s auth.Session) string {
		if s.HasTOTP {
			return "/admin/totp"
		}
		return "/admin/totp/setup"
	}
	// withSession: нет сессии → /login; mfa=true — нужна повышенная сессия, mfa=false — ещё не повышенная.
	withSession := func(mfa bool, h func(c *echo.Context, s auth.Session) error) echo.HandlerFunc {
		return func(c *echo.Context) error {
			s, ok, err := session(c)
			if err != nil {
				return err
			}
			if !ok {
				return c.Redirect(http.StatusSeeOther, "/login")
			}
			if mfa && !s.MFA {
				return c.Redirect(http.StatusSeeOther, mfaStep(s))
			}
			// Роль (ADR 0027): право маршрута проверяется на каждом запросе повышенной сессии.
			if mfa {
				if cp := routeCap(c); !auth.Can(s.Role, cp) {
					return forbidRole(c, s, cp)
				}
			}
			if !mfa && s.MFA {
				return c.Redirect(http.StatusSeeOther, "/admin")
			}
			return h(c, s)
		}
	}
	codeErr := func(c *echo.Context, err error, show func(code int, msg string) error) error {
		switch {
		case errors.Is(err, auth.ErrThrottled):
			setCookie(c, "", -1)
			slog.Warn("admin mfa throttled", "ip", ipKey(c.Request(), d.TrustLoopbackProxy))
			c.Response().Header().Set("Retry-After", "900")
			return showLogin(c, http.StatusTooManyRequests, loginThrottledMsg, "")
		case errors.Is(err, auth.ErrInvalid):
			slog.Warn("admin mfa failed", "ip", ipKey(c.Request(), d.TrustLoopbackProxy))
			return show(http.StatusUnauthorized, codeFailMsg)
		case errors.Is(err, auth.ErrNoSession):
			setCookie(c, "", -1)
			return c.Redirect(http.StatusSeeOther, "/login")
		case errors.Is(err, auth.ErrMFAState):
			return c.Redirect(http.StatusSeeOther, "/admin")
		}
		return err
	}
	verifyPage := func(c *echo.Context, code int, msg string) error {
		v := view.TOTPVerify{CSRF: csrfTok(c), Error: msg}
		if d.Passkeys != nil {
			ctx, cancel := timeout(c)
			v.Passkey = d.Passkeys.Has(ctx, token(c))
			cancel()
			v.PasskeyOnly = v.Passkey && d.PasskeyRequired
		}
		return render(c, code, templates.TOTPVerify(view.Page{Title: "Код подтверждения", Flags: vf}, v))
	}
	e.GET("/admin/totp", withSession(false, func(c *echo.Context, s auth.Session) error {
		if !s.HasTOTP {
			return c.Redirect(http.StatusSeeOther, "/admin/totp/setup")
		}
		return verifyPage(c, http.StatusOK, "")
	}), mw...)
	e.POST("/admin/totp", withSession(false, func(c *echo.Context, s auth.Session) error {
		ctx, cancel := timeout(c)
		defer cancel()
		ntok, err := a.VerifyMFA(ctx, token(c), c.FormValue("code"))
		if errors.Is(err, auth.ErrPasskeyOnly) {
			slog.Warn("admin mfa refused: passkey only", "ip", ipKey(c.Request(), d.TrustLoopbackProxy))
			return verifyPage(c, http.StatusForbidden, passkeyOnlyMsg)
		}
		if err != nil {
			return codeErr(c, err, func(code int, msg string) error { return verifyPage(c, code, msg) })
		}
		setCookie(c, ntok, 0)
		slog.Info("admin mfa ok", "ip", ipKey(c.Request(), d.TrustLoopbackProxy))
		k.logAuth(c, ntok, "auth.mfa")
		return c.Redirect(http.StatusSeeOther, "/admin")
	}), mw...)
	setupPage := func(c *echo.Context, code int, msg string) error {
		ctx, cancel := timeout(c)
		defer cancel()
		en, err := a.BeginEnroll(ctx, token(c))
		if err != nil {
			return codeErr(c, err, func(int, string) error { return err })
		}
		qr, err := view.NewQR(en.URI)
		if err != nil {
			return err
		}
		return render(c, code, templates.TOTPSetup(view.Page{Title: "Настройка входа по коду", Flags: vf}, view.TOTPSetup{CSRF: csrfTok(c), Error: msg, Secret: en.Secret, QR: qr}))
	}
	e.GET("/admin/totp/setup", withSession(false, func(c *echo.Context, s auth.Session) error {
		if s.HasTOTP {
			return c.Redirect(http.StatusSeeOther, "/admin/totp")
		}
		return setupPage(c, http.StatusOK, "")
	}), mw...)
	e.POST("/admin/totp/setup", withSession(false, func(c *echo.Context, s auth.Session) error {
		ctx, cancel := timeout(c)
		defer cancel()
		ntok, codes, err := a.CompleteEnroll(ctx, token(c), c.FormValue("code"))
		if err != nil {
			return codeErr(c, err, func(code int, msg string) error { return setupPage(c, code, msg) })
		}
		setCookie(c, ntok, 0)
		slog.Info("admin totp enrolled", "ip", ipKey(c.Request(), d.TrustLoopbackProxy))
		k.logAuth(c, ntok, "auth.totp_enroll")
		return render(c, http.StatusOK, templates.RecoveryCodes(view.Page{Title: "Коды восстановления", Flags: vf}, view.RecoveryCodes{Codes: codes}))
	}), mw...)
	k.mw = mw
	k.withMFA = func(h func(c *echo.Context, s auth.Session) error) echo.HandlerFunc { return withSession(true, h) }
	// Ключ доступа — альтернатива коду на этом же шаге (ADR 0023); TOTP остаётся.
	registerPasskeyLogin(e, k)
	registerActionPasskey(e, k, k.withMFA)
	registerPasskeys(e, k, func(h func(c *echo.Context, s auth.Session) error) echo.HandlerFunc {
		return withSession(false, func(c *echo.Context, s auth.Session) error {
			if !s.HasTOTP {
				return c.Redirect(http.StatusSeeOther, "/admin/totp/setup")
			}
			return h(c, s)
		})
	}, verifyPage, codeErr)
	registerEnroll(e, k)
	registerAdminCatalog(e, k)
	registerAdminStats(e, k)
}
