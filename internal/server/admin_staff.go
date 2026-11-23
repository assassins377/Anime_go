package server

import (
	"context"
	"errors"
	"log/slog"
	"net/http"

	"github.com/labstack/echo/v5"

	"goanime/internal/auth"
	"goanime/internal/manage"
	"goanime/web/templates"
	"goanime/web/view"
)

// AdminStaff — учётки персонала (реализует manage.Service; ADR 0027). Маршруты /admin/staff — только Admin
// (CapStaff в adminRouteCaps); создание модератора — с повторным кодом.
type AdminStaff interface {
	Staff(ctx context.Context) ([]manage.StaffMember, error)
	CreateModerator(ctx context.Context, a manage.Actor, username string) (int64, string, error)
	SetModeratorDisabled(ctx context.Context, a manage.Actor, id int64, disabled bool) error
	SetStaffRole(ctx context.Context, a manage.Actor, id int64, role, notify string) error
}

var roleLabels = map[string]string{auth.RoleAdmin: "администратор", auth.RoleModerator: "модератор"}

func registerAdminStaff(e *echo.Echo, k *adminKit, h func(func(*echo.Context, auth.Session) error) echo.HandlerFunc,
	reauth func(*echo.Context, string) (bool, error), bar func(*echo.Context, auth.Session, string) view.AdminBar, page func(string) view.Page) {
	st := k.d.AdminStaff
	if st == nil {
		return
	}
	show := func(c *echo.Context, s auth.Session, code int, m view.AdminStaff) error {
		ctx, cancel := k.timeout(c)
		defer cancel()
		list, err := st.Staff(ctx)
		if err != nil {
			return err
		}
		m.Bar = bar(c, s, "staff")
		m.ActionPasskey = k.actionPasskeyOn()
		if m.Error == "" {
			m.Error = adminErrors[c.QueryParam("e")]
		}
		for _, r := range list {
			m.Items = append(m.Items, view.AdminStaffRow{
				ID: r.ID, Username: r.Username, Role: roleLabels[r.Role], RoleKey: r.Role,
				Self: r.ID == s.UserID, Disabled: r.Disabled, Created: fmtTime(r.Created), TOTP: r.TOTP, Passkeys: r.Passkeys,
			})
		}
		return render(c, code, templates.AdminStaffPage(page("Персонал"), m))
	}
	e.GET("/admin/staff", h(func(c *echo.Context, s auth.Session) error {
		return show(c, s, http.StatusOK, view.AdminStaff{})
	}), k.mw...)
	e.POST("/admin/staff", h(func(c *echo.Context, s auth.Session) error {
		// Повторный код до любых изменений (ADR 0021): новая учётка персонала — критическое действие.
		if ok, err := reauth(c, "/admin/staff"); !ok {
			return err
		}
		ctx, cancel := k.timeout(c)
		defer cancel()
		name := c.FormValue("username")
		if len(name) > 64 {
			name = name[:64]
		}
		_, pw, err := st.CreateModerator(ctx, k.actor(c, s), name)
		var bad manage.Invalid
		switch {
		case errors.As(err, &bad):
			return show(c, s, http.StatusUnprocessableEntity, view.AdminStaff{Error: bad["username"], Username: name})
		case errors.Is(err, manage.ErrConflict):
			return show(c, s, http.StatusConflict, view.AdminStaff{Error: "Это имя уже занято.", Username: name})
		case errors.Is(err, manage.ErrForbidden):
			return forbidRole(c, s, auth.CapStaff)
		case err != nil:
			return err
		}
		slog.Info("admin moderator created", "ip", ipKey(c.Request(), k.d.TrustLoopbackProxy))
		n, _ := auth.NormalizeUsername(name)
		return show(c, s, http.StatusOK, view.AdminStaff{NewUser: n, NewPassword: pw})
	}), k.mw...)
	e.POST("/admin/staff/:id/disable", h(func(c *echo.Context, s auth.Session) error {
		return staffToggle(c, s, k, st, reauth, show, true)
	}), k.mw...)
	e.POST("/admin/staff/:id/enable", h(func(c *echo.Context, s auth.Session) error {
		return staffToggle(c, s, k, st, reauth, show, false)
	}), k.mw...)
	registerAdminRoleManagement(e, k, h, st)
}

func staffToggle(c *echo.Context, s auth.Session, k *adminKit, st AdminStaff,
	reauth func(*echo.Context, string) (bool, error),
	show func(*echo.Context, auth.Session, int, view.AdminStaff) error, disabled bool) error {
	raw := c.Param("id")
	id := int64(0)
	for i, ch := range raw {
		if ch < '0' || ch > '9' || i > 10 {
			return show(c, s, http.StatusNotFound, view.AdminStaff{Error: "Учётка не найдена."})
		}
		id = id*10 + int64(ch-'0')
	}
	if id < 1 {
		return show(c, s, http.StatusNotFound, view.AdminStaff{Error: "Учётка не найдена."})
	}
	action := auth.ActionStaffEnable
	params := map[string]any{"disabled": disabled}
	if disabled {
		action = auth.ActionStaffDisable
	}
	if ok, err := k.confirmCritical(c, action, auth.TargetAdminUser, id, params, reauth, "/admin/staff", func(code int, key string) error {
		return show(c, s, code, view.AdminStaff{Error: adminErrors[key]})
	}); !ok {
		return err
	}
	ctx, cancel := k.timeout(c)
	defer cancel()
	err := st.SetModeratorDisabled(ctx, k.actor(c, s), id, disabled)
	switch {
	case errors.Is(err, manage.ErrForbidden):
		return show(c, s, http.StatusForbidden, view.AdminStaff{Error: "Нельзя заблокировать эту учётку."})
	case errors.Is(err, manage.ErrNotFound):
		return show(c, s, http.StatusNotFound, view.AdminStaff{Error: "Учётка не найдена."})
	case errors.Is(err, manage.ErrNoChange):
		return show(c, s, http.StatusOK, view.AdminStaff{Error: "Изменений нет."})
	case err != nil:
		return err
	}
	msg := adminNotices["staff_enabled"]
	if disabled {
		msg = adminNotices["staff_disabled"]
	}
	return show(c, s, http.StatusOK, view.AdminStaff{Notice: msg})
}
