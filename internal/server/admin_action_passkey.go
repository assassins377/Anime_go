package server

import (
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strconv"

	"github.com/labstack/echo/v5"

	"goanime/internal/auth"
)

const (
	actionPasskeyFailMsg = "Ключ доступа не подтверждён. Действие не выполнено."
	actionNoPasskeyMsg   = "Чтобы подтвердить это действие, добавьте ключ доступа на странице «Ключи доступа»."
)

func (k *adminKit) actionPasskeyOn() bool {
	return k.d.Flags.Enabled("admin_action_passkey_confirm")
}

// deletePasskey — удаление тайтла, эпизода и кадра подтверждается ключом: только для модератора при флаге
// admin_action_passkey_confirm (ADR 0069/0073). Admin подтверждает удаление повторным кодом, как раньше.
func (k *adminKit) deletePasskey(s auth.Session) bool {
	return k.actionPasskeyOn() && s.Role == auth.RoleModerator
}

func (k *adminKit) roleManagementOn() bool {
	return k.d.Flags.Enabled("admin_role_management")
}

func registerActionPasskey(e *echo.Echo, k *adminKit, h func(func(*echo.Context, auth.Session) error) echo.HandlerFunc) {
	if k.d.Passkeys == nil || (!k.actionPasskeyOn() && !k.roleManagementOn()) {
		return
	}
	pk := k.d.Passkeys
	e.POST("/admin/action-passkey/options", h(func(c *echo.Context, s auth.Session) error {
		ctx, cancel := k.timeout(c)
		defer cancel()
		action := c.FormValue("action")
		targetType := c.FormValue("target_type")
		id, err := strconv.ParseInt(c.FormValue("target_id"), 10, 64)
		if err != nil || id < 1 {
			return jsonErr(c, http.StatusUnprocessableEntity, "invalid")
		}
		params, err := parseActionParams(c.FormValue("params"))
		if err != nil {
			return jsonErr(c, http.StatusUnprocessableEntity, "invalid")
		}
		// Маршрут открыт модератору только ради удаления тайтла/эпизода/кадра (ADR 0069/0073);
		// прочие действия (блокировки, роли) подтверждает только Admin.
		if s.Role != auth.RoleAdmin && (!k.actionPasskeyOn() || !auth.ModeratorAction(action)) {
			slog.Warn("admin action passkey options forbidden by role", "role", s.Role, "action", action)
			return jsonErr(c, http.StatusForbidden, "forbidden")
		}
		b, err := pk.ConfirmOptions(ctx, k.token(c), action, targetType, id, params, auth.Actor{IP: ipKey(c.Request(), k.d.TrustLoopbackProxy)})
		var denied auth.ActionConfirmDenied
		switch {
		case errors.As(err, &denied) && denied.Reason == "no_passkey":
			return jsonErr(c, http.StatusConflict, "no_passkey")
		case errors.As(err, &denied) && errors.Is(denied, auth.ErrThrottled):
			c.Response().Header().Set("Retry-After", "900")
			return jsonErr(c, http.StatusTooManyRequests, "throttled")
		case errors.As(err, &denied):
			return jsonErr(c, http.StatusUnauthorized, "invalid")
		case errors.Is(err, auth.ErrNoPasskey):
			return jsonErr(c, http.StatusConflict, "no_passkey")
		case errors.Is(err, auth.ErrThrottled):
			c.Response().Header().Set("Retry-After", "900")
			return jsonErr(c, http.StatusTooManyRequests, "throttled")
		case errors.Is(err, auth.ErrNoSession), errors.Is(err, auth.ErrMFAState):
			return jsonErr(c, http.StatusUnauthorized, "session")
		case err != nil:
			return err
		}
		return jsonOptions(c, b)
	}), k.mw...)
}

func parseActionParams(raw string) (map[string]any, error) {
	if raw == "" {
		return map[string]any{}, nil
	}
	var m map[string]any
	if err := json.Unmarshal([]byte(raw), &m); err != nil {
		return nil, err
	}
	return m, nil
}

// confirmCritical — при выключенном флаге повторный TOTP; при включённом — только ключ (ADR 0064).
// false значит, что ответ уже отправлен (или его отправит fail).
func (k *adminKit) confirmCritical(c *echo.Context, action, targetType string, targetID int64, params map[string]any,
	reauth func(*echo.Context, string) (bool, error), back string, fail func(code int, key string) error) (bool, error) {
	if !k.actionPasskeyOn() {
		return reauth(c, back)
	}
	if k.d.Passkeys == nil {
		slog.Warn("admin action passkey refused", "reason", "no_passkey", "action", action)
		return false, fail(http.StatusForbidden, "no_passkey")
	}
	ctx, cancel := k.timeout(c)
	defer cancel()
	cred := c.FormValue("credential")
	var body []byte
	if len(cred) <= auth.PasskeyBodyMax {
		body = []byte(cred)
	}
	err := k.d.Passkeys.Confirm(ctx, k.token(c), action, targetType, targetID, params, body, auth.Actor{IP: ipKey(c.Request(), k.d.TrustLoopbackProxy)})
	var denied auth.ActionConfirmDenied
	switch {
	case err == nil:
		return true, nil
	case errors.As(err, &denied) && denied.Reason == "no_passkey", errors.Is(err, auth.ErrNoPasskey):
		slog.Warn("admin action passkey refused", "reason", "no_passkey", "action", action)
		return false, fail(http.StatusForbidden, "no_passkey")
	case errors.As(err, &denied) && errors.Is(denied, auth.ErrThrottled), errors.Is(err, auth.ErrThrottled):
		slog.Warn("admin action passkey throttled", "action", action)
		c.Response().Header().Set("Retry-After", "900")
		return false, fail(http.StatusTooManyRequests, "passkey_throttle")
	case errors.Is(err, auth.ErrNoSession), errors.Is(err, auth.ErrMFAState):
		k.setCookie(c, "", -1)
		return false, c.Redirect(http.StatusSeeOther, "/login")
	case err != nil:
		slog.Warn("admin action passkey refused", "reason", "invalid", "action", action)
		return false, fail(http.StatusForbidden, "passkey")
	}
	return false, err
}

// confirmPasskeyOnly — подтверждение только ключом, без запасного TOTP (ADR 0066).
func (k *adminKit) confirmPasskeyOnly(c *echo.Context, action, targetType string, targetID int64, params map[string]any, fail func(code int, key string) error) (bool, error) {
	if k.d.Passkeys == nil {
		slog.Warn("admin action passkey refused", "reason", "no_passkey", "action", action)
		return false, fail(http.StatusForbidden, "no_passkey")
	}
	ctx, cancel := k.timeout(c)
	defer cancel()
	cred := c.FormValue("credential")
	var body []byte
	if len(cred) <= auth.PasskeyBodyMax {
		body = []byte(cred)
	}
	err := k.d.Passkeys.Confirm(ctx, k.token(c), action, targetType, targetID, params, body, auth.Actor{IP: ipKey(c.Request(), k.d.TrustLoopbackProxy)})
	var denied auth.ActionConfirmDenied
	switch {
	case err == nil:
		return true, nil
	case errors.As(err, &denied) && denied.Reason == "no_passkey", errors.Is(err, auth.ErrNoPasskey):
		slog.Warn("admin action passkey refused", "reason", "no_passkey", "action", action)
		return false, fail(http.StatusForbidden, "no_passkey")
	case errors.As(err, &denied) && errors.Is(denied, auth.ErrThrottled), errors.Is(err, auth.ErrThrottled):
		slog.Warn("admin action passkey throttled", "action", action)
		c.Response().Header().Set("Retry-After", "900")
		return false, fail(http.StatusTooManyRequests, "passkey_throttle")
	case errors.Is(err, auth.ErrNoSession), errors.Is(err, auth.ErrMFAState):
		k.setCookie(c, "", -1)
		return false, c.Redirect(http.StatusSeeOther, "/login")
	case err != nil:
		slog.Warn("admin action passkey refused", "reason", "invalid", "action", action)
		return false, fail(http.StatusForbidden, "passkey")
	}
	return false, err
}
