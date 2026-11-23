package server

import (
	"errors"
	"log/slog"
	"net/http"

	"github.com/labstack/echo/v5"

	"goanime/internal/auth"
)

// registerPasskeyLogin — вход по ключу вместо пароля (ADR 0062). Без флага или без Passkeys
// маршруты не регистрируются; парольная форма не меняется.
func registerPasskeyLogin(e *echo.Echo, k *adminKit) {
	if k.d.Passkeys == nil || !k.d.Flags.Enabled("admin_passkey_login") {
		return
	}
	pk := k.d.Passkeys
	secure := k.d.SecureCookies
	name := passkeyLoginCookieName(secure)
	maxAge := int(auth.ChallengeTTL.Seconds())
	setPK := func(c *echo.Context, tok string, age int) {
		c.SetCookie(&http.Cookie{Name: name, Value: tok, Path: "/", MaxAge: age, HttpOnly: true, Secure: secure, SameSite: http.SameSiteLaxMode})
	}
	pkTok := func(c *echo.Context) string {
		if ck, err := c.Cookie(name); err == nil {
			return ck.Value
		}
		return ""
	}
	e.POST("/login/passkey/options", func(c *echo.Context) error {
		ctx, cancel := k.timeout(c)
		defer cancel()
		ip := ipKey(c.Request(), k.d.TrustLoopbackProxy)
		b, tok, err := pk.DiscoverOptions(ctx, pkTok(c), ip)
		if errors.Is(err, auth.ErrThrottled) {
			slog.Warn("admin passkey login throttled", "ip", ip)
			c.Response().Header().Set("Retry-After", "900")
			return jsonErr(c, http.StatusTooManyRequests, "throttled")
		}
		if err != nil {
			return err
		}
		setPK(c, tok, maxAge)
		return jsonOptions(c, b)
	}, k.mw...)
	e.POST("/login/passkey", func(c *echo.Context) error {
		ctx, cancel := k.timeout(c)
		defer cancel()
		ip := ipKey(c.Request(), k.d.TrustLoopbackProxy)
		cred := c.FormValue("credential")
		var body []byte
		if len(cred) <= auth.PasskeyBodyMax {
			body = []byte(cred)
		}
		tok, err := pk.DiscoverLogin(ctx, pkTok(c), body, ip)
		switch {
		case errors.Is(err, auth.ErrThrottled):
			slog.Warn("admin passkey login throttled", "ip", ip)
			c.Response().Header().Set("Retry-After", "900")
			return k.showLogin(c, http.StatusTooManyRequests, loginThrottledMsg, "")
		case errors.Is(err, auth.ErrInvalid):
			slog.Warn("admin passkey login failed", "ip", ip)
			return k.showLogin(c, http.StatusUnauthorized, loginFailMsg, "")
		case err != nil:
			return err
		}
		if old := k.token(c); old != "" {
			_ = k.a.Logout(ctx, old)
		}
		setPK(c, "", -1)
		k.setCookie(c, tok, 0)
		slog.Info("admin passkey login ok", "ip", ip)
		k.logAuth(c, tok, "auth.login_passkey")
		return c.Redirect(http.StatusSeeOther, "/admin")
	}, k.mw...)
}
