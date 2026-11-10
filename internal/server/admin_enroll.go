package server

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"time"

	"github.com/labstack/echo/v5"

	"goanime/internal/auth"
	"goanime/internal/ratelimit"
	"goanime/web/templates"
	"goanime/web/view"
)

// AdminEnroll — регистрация первого ключа по одноразовому коду из bin/admin passkey-enroll (реализует
// *auth.Passkeys; ADR 0027). Код даёт доступ только к этим страницам и только для своей учётки.
type AdminEnroll interface {
	EnrollGuard(ctx context.Context, ipKey string) error
	EnrollCheck(ctx context.Context, code string) (auth.EnrollUser, error)
	EnrollOptions(ctx context.Context, code string) ([]byte, error)
	EnrollComplete(ctx context.Context, code, name string, body []byte, a auth.Actor) (auth.EnrollUser, error)
}

const (
	enrollCookie  = "hp_enroll" // принятый код: HttpOnly, SameSite=Strict, Path=/admin/enroll, до истечения кода
	enrollPath    = "/admin/enroll"
	enrollFailMsg = "Код регистрации неверен, уже использован или истёк. Попросите новый у администратора сервера."
)

var enrollErrors = map[string]string{
	"name":    "Название ключа: от 1 до 64 символов.",
	"limit":   "Достигнут предел ключей доступа.",
	"passkey": "Ключ не добавлен: устройство не подтвердило регистрацию. Попробуйте ещё раз.",
}

// registerEnroll — /admin/enroll*: без сессии админки; все запросы, кроме формы ввода кода, проходят
// лимит по адресу (EnrollGuard) — подбор кода через cookie тоже ограничен. Изменения — POST с _csrf,
// Origin и Fetch Metadata (k.mw).
func registerEnroll(e *echo.Echo, k *adminKit) {
	en := k.d.Enroll
	if en == nil {
		return
	}
	secure := k.d.SecureCookies
	setCode := func(c *echo.Context, v string, maxAge int) {
		c.SetCookie(&http.Cookie{Name: enrollCookie, Value: v, Path: enrollPath, MaxAge: maxAge, HttpOnly: true, Secure: secure, SameSite: http.SameSiteStrictMode})
	}
	code := func(c *echo.Context) string {
		if ck, err := c.Cookie(enrollCookie); err == nil {
			return ck.Value
		}
		return ""
	}
	pg := view.Page{Title: "Регистрация ключа доступа", Flags: k.vf}
	showCode := func(c *echo.Context, status int, msg string) error {
		return render(c, status, templates.EnrollCode(pg, view.EnrollCode{CSRF: k.csrf(c), Error: msg}))
	}
	ipk := func(c *echo.Context) string { return ipKey(c.Request(), k.d.TrustLoopbackProxy) }
	// guard — лимит по адресу; false — ответ 429 уже отправлен.
	guard := func(c *echo.Context, ctx context.Context, asJSON bool) (bool, error) {
		err := en.EnrollGuard(ctx, ipk(c))
		if errors.Is(err, auth.ErrThrottled) {
			slog.Warn("admin enroll throttled", "ip", ipk(c))
			c.Response().Header().Set("Retry-After", "900")
			if asJSON {
				return false, jsonErr(c, http.StatusTooManyRequests, "throttled")
			}
			return false, showCode(c, http.StatusTooManyRequests, loginThrottledMsg)
		}
		return err == nil, err
	}
	e.GET(enrollPath, func(c *echo.Context) error { return showCode(c, http.StatusOK, "") }, k.mw...)
	e.POST(enrollPath, func(c *echo.Context) error {
		ctx, cancel := k.timeout(c)
		defer cancel()
		if ok, err := guard(c, ctx, false); !ok {
			return err
		}
		raw := c.FormValue("code")
		u, err := en.EnrollCheck(ctx, raw)
		if errors.Is(err, auth.ErrEnrollCode) {
			slog.Warn("admin enroll code rejected", "ip", ipk(c))
			return showCode(c, http.StatusUnauthorized, enrollFailMsg)
		}
		if err != nil {
			return err
		}
		norm, _ := auth.NormalizeEnrollCode(raw)
		setCode(c, norm, max(1, int(time.Until(u.Expires).Seconds())))
		return c.Redirect(http.StatusSeeOther, enrollPath+"/key")
	}, k.mw...)
	// withCode — действующий код из cookie; иначе cookie удаляется и форма кода.
	withCode := func(asJSON bool, h func(c *echo.Context, ctx context.Context, code string, u auth.EnrollUser) error) echo.HandlerFunc {
		return func(c *echo.Context) error {
			ctx, cancel := k.timeout(c)
			defer cancel()
			if ok, err := guard(c, ctx, asJSON); !ok {
				return err
			}
			v := code(c)
			u, err := en.EnrollCheck(ctx, v)
			if errors.Is(err, auth.ErrEnrollCode) {
				setCode(c, "", -1)
				if asJSON {
					return jsonErr(c, http.StatusUnauthorized, "code")
				}
				if c.Request().Method == http.MethodGet && v == "" {
					return c.Redirect(http.StatusSeeOther, enrollPath)
				}
				return showCode(c, http.StatusUnauthorized, enrollFailMsg)
			}
			if err != nil {
				return err
			}
			return h(c, ctx, v, u)
		}
	}
	keyPage := func(c *echo.Context, status int, u auth.EnrollUser, m view.EnrollKey) error {
		m.CSRF, m.Username, m.Expires = k.csrf(c), u.Username, fmtTime(u.Expires)+" UTC"
		return render(c, status, templates.EnrollKey(pg, m))
	}
	e.GET(enrollPath+"/key", withCode(false, func(c *echo.Context, _ context.Context, _ string, u auth.EnrollUser) error {
		return keyPage(c, http.StatusOK, u, view.EnrollKey{Error: enrollErrors[c.QueryParam("e")]})
	}), k.mw...)
	e.POST(enrollPath+"/options", withCode(true, func(c *echo.Context, ctx context.Context, v string, _ auth.EnrollUser) error {
		b, err := en.EnrollOptions(ctx, v)
		switch {
		case errors.Is(err, auth.ErrPasskeyLimit):
			return jsonErr(c, http.StatusConflict, "limit")
		case errors.Is(err, auth.ErrEnrollCode):
			return jsonErr(c, http.StatusUnauthorized, "code")
		case err != nil:
			return err
		}
		return jsonOptions(c, b)
	}), k.mw...)
	e.POST(enrollPath+"/key", withCode(false, func(c *echo.Context, ctx context.Context, v string, u auth.EnrollUser) error {
		body := c.FormValue("credential")
		if len(body) > auth.PasskeyBodyMax {
			body = ""
		}
		_, err := en.EnrollComplete(ctx, v, c.FormValue("name"), []byte(body), auth.Actor{IP: ratelimit.ClientIP(c.Request(), k.d.TrustLoopbackProxy)})
		switch {
		case errors.Is(err, auth.ErrPasskeyName):
			return c.Redirect(http.StatusSeeOther, enrollPath+"/key?e=name")
		case errors.Is(err, auth.ErrPasskeyLimit):
			return c.Redirect(http.StatusSeeOther, enrollPath+"/key?e=limit")
		case errors.Is(err, auth.ErrInvalid):
			slog.Warn("admin enroll registration failed", "ip", ipk(c))
			return c.Redirect(http.StatusSeeOther, enrollPath+"/key?e=passkey")
		case errors.Is(err, auth.ErrEnrollCode):
			setCode(c, "", -1)
			return showCode(c, http.StatusUnauthorized, enrollFailMsg)
		case err != nil:
			return err
		}
		setCode(c, "", -1)
		slog.Info("admin passkey enrolled by code", "ip", ipk(c))
		return keyPage(c, http.StatusOK, u, view.EnrollKey{Done: true})
	}), k.mw...)
}
