package server

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strconv"

	"github.com/labstack/echo/v5"

	"goanime/internal/auth"
	"goanime/internal/ratelimit"
	"goanime/web/templates"
	"goanime/web/view"
)

// AdminPasskeys — ключи доступа администратора (реализует *auth.Passkeys; ADR 0023). nil в Deps —
// маршруты не регистрируются, второй фактор только TOTP.
type AdminPasskeys interface {
	Has(ctx context.Context, tok string) bool
	LoginOptions(ctx context.Context, tok string) ([]byte, error)
	Login(ctx context.Context, tok string, body []byte) (string, error)
	RegisterOptions(ctx context.Context, tok, code string) ([]byte, error)
	Register(ctx context.Context, tok, name string, body []byte, a auth.Actor) (int64, error)
	List(ctx context.Context, tok string) ([]auth.Passkey, error)
	Revoke(ctx context.Context, tok, code string, id int64, a auth.Actor) error
	DiscoverOptions(ctx context.Context, tok, ipKey string) (opts []byte, cookieTok string, err error)
	DiscoverLogin(ctx context.Context, tok string, body []byte, ipKey string) (string, error)
	ConfirmOptions(ctx context.Context, tok, action, targetType string, targetID int64, params map[string]any, a auth.Actor) ([]byte, error)
	Confirm(ctx context.Context, tok, action, targetType string, targetID int64, params map[string]any, body []byte, a auth.Actor) error
}

const passkeyFailMsg = "Ключ доступа не подтверждён. Попробуйте ещё раз или введите код."

// jsonOptions — параметры WebAuthn для passkey.js (уже сериализованы библиотекой).
func jsonOptions(c *echo.Context, b []byte) error {
	return c.Blob(http.StatusOK, "application/json; charset=utf-8", b)
}

func jsonErr(c *echo.Context, code int, e string) error {
	return c.JSON(code, map[string]string{"error": e}) // фиксированный словарь, без деталей
}

// registerPasskeys: вход по ключу после пароля (вместо кода) и управление своими ключами.
// Все изменения — POST с токеном формы _csrf, Origin и Fetch Metadata (k.mw).
func registerPasskeys(e *echo.Echo, k *adminKit, pre func(h func(c *echo.Context, s auth.Session) error) echo.HandlerFunc,
	verifyPage func(c *echo.Context, code int, msg string) error, codeErr func(c *echo.Context, err error, show func(code int, msg string) error) error) {
	pk := k.d.Passkeys
	if pk == nil {
		return
	}
	ip := func(c *echo.Context) string { return ratelimit.ClientIP(c.Request(), k.d.TrustLoopbackProxy) }
	credential := func(c *echo.Context) []byte {
		v := c.FormValue("credential")
		if len(v) > auth.PasskeyBodyMax {
			return nil
		}
		return []byte(v)
	}
	// Вход: параметры и проверка ответа. Сессия повышается (новый токен) только после полной проверки.
	e.POST("/admin/passkey/options", pre(func(c *echo.Context, s auth.Session) error {
		ctx, cancel := k.timeout(c)
		defer cancel()
		b, err := pk.LoginOptions(ctx, k.token(c))
		switch {
		case errors.Is(err, auth.ErrNoPasskey), errors.Is(err, auth.ErrMFAState):
			return jsonErr(c, http.StatusConflict, "unavailable")
		case errors.Is(err, auth.ErrNoSession):
			return jsonErr(c, http.StatusUnauthorized, "session")
		case err != nil:
			return err
		}
		return jsonOptions(c, b)
	}), k.mw...)
	e.POST("/admin/passkey", pre(func(c *echo.Context, s auth.Session) error {
		ctx, cancel := k.timeout(c)
		defer cancel()
		ntok, err := pk.Login(ctx, k.token(c), credential(c))
		if err != nil {
			return codeErr(c, err, func(code int, _ string) error { return verifyPage(c, code, passkeyFailMsg) })
		}
		k.setCookie(c, ntok, 0)
		slog.Info("admin passkey ok", "ip", ipKey(c.Request(), k.d.TrustLoopbackProxy))
		k.logAuth(c, ntok, "auth.mfa_passkey")
		return c.Redirect(http.StatusSeeOther, "/admin")
	}), k.mw...)

	// Управление: только повышенная сессия; добавление и отзыв — со свежим кодом TOTP.
	page := func(c *echo.Context, s auth.Session, code int) error {
		ctx, cancel := k.timeout(c)
		defer cancel()
		list, err := pk.List(ctx, k.token(c))
		if err != nil {
			return err
		}
		m := view.AdminPasskeys{Bar: k.bar(c, s, "passkeys"), Notice: adminNotices[c.QueryParam("ok")], Error: passkeyErrors[c.QueryParam("e")],
			Max: auth.PasskeyMax}
		m.Bar.PasskeysOn = true
		// ADR 0027: при обязательном ключе первый ключ — только по коду регистрации, последний не удаляется.
		m.EnrollOnly = k.d.PasskeyRequired && len(list) == 0
		m.KeepLast = k.d.PasskeyRequired && len(list) == 1
		for _, p := range list {
			r := view.AdminPasskey{ID: p.ID, Name: p.Name, Synced: p.Synced, Created: fmtTime(p.Created)}
			if !p.LastUsed.IsZero() {
				r.LastUsed = fmtTime(p.LastUsed)
			}
			m.Keys = append(m.Keys, r)
		}
		return render(c, code, templates.AdminPasskeysPage(view.Page{Title: "Ключи доступа", Flags: k.vf}, m))
	}
	e.GET("/admin/passkeys", k.withMFA(func(c *echo.Context, s auth.Session) error { return page(c, s, http.StatusOK) }), k.mw...)
	// throttled — общий лимит второго фактора исчерпан: сессия уже отозвана.
	throttled := func(c *echo.Context) {
		k.setCookie(c, "", -1)
		c.Response().Header().Set("Retry-After", "900")
	}
	e.POST("/admin/passkeys/options", k.withMFA(func(c *echo.Context, s auth.Session) error {
		ctx, cancel := k.timeout(c)
		defer cancel()
		b, err := pk.RegisterOptions(ctx, k.token(c), c.FormValue("code"))
		switch {
		case errors.Is(err, auth.ErrThrottled):
			throttled(c)
			return jsonErr(c, http.StatusTooManyRequests, "throttled")
		case errors.Is(err, auth.ErrInvalid):
			return jsonErr(c, http.StatusUnauthorized, "code")
		case errors.Is(err, auth.ErrPasskeyLimit):
			return jsonErr(c, http.StatusConflict, "limit")
		case errors.Is(err, auth.ErrEnrollCodeRequired):
			return jsonErr(c, http.StatusConflict, "enroll_code")
		case errors.Is(err, auth.ErrNoSession), errors.Is(err, auth.ErrMFAState):
			return jsonErr(c, http.StatusUnauthorized, "session")
		case err != nil:
			return err
		}
		return jsonOptions(c, b)
	}), k.mw...)
	e.POST("/admin/passkeys", k.withMFA(func(c *echo.Context, s auth.Session) error {
		ctx, cancel := k.timeout(c)
		defer cancel()
		_, err := pk.Register(ctx, k.token(c), c.FormValue("name"), credential(c), auth.Actor{IP: ip(c)})
		switch {
		case errors.Is(err, auth.ErrPasskeyName):
			return c.Redirect(http.StatusSeeOther, "/admin/passkeys?e=name")
		case errors.Is(err, auth.ErrPasskeyLimit):
			return c.Redirect(http.StatusSeeOther, "/admin/passkeys?e=limit")
		case errors.Is(err, auth.ErrInvalid):
			slog.Warn("admin passkey registration failed", "ip", ipKey(c.Request(), k.d.TrustLoopbackProxy))
			return c.Redirect(http.StatusSeeOther, "/admin/passkeys?e=passkey")
		case errors.Is(err, auth.ErrNoSession), errors.Is(err, auth.ErrMFAState):
			return c.Redirect(http.StatusSeeOther, "/login")
		case err != nil:
			return err
		}
		return c.Redirect(http.StatusSeeOther, "/admin/passkeys?ok=passkey_added")
	}), k.mw...)
	e.POST("/admin/passkeys/:id/revoke", k.withMFA(func(c *echo.Context, s auth.Session) error {
		id, err := strconv.ParseInt(c.Param("id"), 10, 64)
		if err != nil || id <= 0 {
			return echo.NewHTTPError(http.StatusNotFound, "")
		}
		ctx, cancel := k.timeout(c)
		defer cancel()
		switch err := pk.Revoke(ctx, k.token(c), c.FormValue("code"), id, auth.Actor{IP: ip(c)}); {
		case errors.Is(err, auth.ErrThrottled):
			throttled(c)
			return k.showLogin(c, http.StatusTooManyRequests, loginThrottledMsg, "")
		case errors.Is(err, auth.ErrInvalid):
			return c.Redirect(http.StatusSeeOther, "/admin/passkeys?e=code")
		case errors.Is(err, auth.ErrNotFound):
			return echo.NewHTTPError(http.StatusNotFound, "")
		case errors.Is(err, auth.ErrLastPasskey):
			return c.Redirect(http.StatusSeeOther, "/admin/passkeys?e=last")
		case errors.Is(err, auth.ErrNoSession), errors.Is(err, auth.ErrMFAState):
			return c.Redirect(http.StatusSeeOther, "/login")
		case err != nil:
			return err
		}
		return c.Redirect(http.StatusSeeOther, "/admin/passkeys?ok=passkey_revoked")
	}), k.mw...)
}

var passkeyErrors = map[string]string{
	"code":    codeFailMsg + " Действие не выполнено.",
	"name":    "Название ключа: от 1 до 64 символов.",
	"limit":   "Достигнут предел ключей доступа.",
	"passkey": "Ключ не добавлен: устройство не подтвердило регистрацию. Попробуйте ещё раз.",
	"last":    "Последний ключ доступа не удаляется: вход по коду для учётки с ключом выключен. При утере всех ключей — bin/admin passkey-reset.",
}
