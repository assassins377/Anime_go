package server

import (
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/labstack/echo/v5"

	"goanime/internal/auth"
	"goanime/internal/manage"
	"goanime/internal/viewer"
	"goanime/web/templates"
	"goanime/web/view"
)

func registerAdminRoleManagement(e *echo.Echo, k *adminKit, h func(func(*echo.Context, auth.Session) error) echo.HandlerFunc, st AdminStaff) {
	if !k.roleManagementOn() {
		return
	}
	show := func(c *echo.Context, s auth.Session, code int, m view.AdminStaffRoles) error {
		ctx, cancel := k.timeout(c)
		defer cancel()
		list, err := st.Staff(ctx)
		if err != nil {
			return err
		}
		m.Bar = k.bar(c, s, "staff-roles")
		if m.Error == "" {
			m.Error = adminErrors[c.QueryParam("e")]
		}
		if m.Notice == "" {
			m.Notice = adminNotices[c.QueryParam("ok")]
		}
		activeAdmins := 0
		for _, r := range list {
			if r.Role == auth.RoleAdmin && !r.Disabled {
				activeAdmins++
			}
		}
		for _, r := range list {
			row := view.AdminStaffRoleRow{
				ID: r.ID, Username: r.Username, Role: roleLabels[r.Role], RoleKey: r.Role,
				Self: r.ID == s.UserID, Disabled: r.Disabled,
			}
			if r.Role == auth.RoleAdmin && !r.Disabled && activeAdmins <= 1 {
				row.LastAdmin = true
			}
			row.CanGrant = r.Role == auth.RoleModerator && !r.Disabled && !row.Self
			row.CanRevoke = r.Role == auth.RoleAdmin && !row.Self && !row.LastAdmin
			m.Items = append(m.Items, row)
		}
		return render(c, code, templates.AdminStaffRolesPage(view.Page{Title: "Роли администраторов", Flags: k.vf}, m))
	}
	e.GET("/admin/staff/roles", h(func(c *echo.Context, s auth.Session) error {
		return show(c, s, http.StatusOK, view.AdminStaffRoles{})
	}), k.mw...)
	e.POST("/admin/staff/:id/grant-admin", h(func(c *echo.Context, s auth.Session) error {
		return staffRoleChange(c, s, k, st, show, auth.ActionStaffGrantAdmin, auth.RoleAdmin)
	}), k.mw...)
	e.POST("/admin/staff/:id/revoke-admin", h(func(c *echo.Context, s auth.Session) error {
		return staffRoleChange(c, s, k, st, show, auth.ActionStaffRevokeAdmin, auth.RoleModerator)
	}), k.mw...)
}

func staffRoleChange(c *echo.Context, s auth.Session, k *adminKit, st AdminStaff,
	show func(*echo.Context, auth.Session, int, view.AdminStaffRoles) error, action, role string) error {
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || id < 1 {
		return show(c, s, http.StatusNotFound, view.AdminStaffRoles{Error: "Учётка не найдена."})
	}
	email, ok := viewer.NormalizeEmail(strings.TrimSpace(c.FormValue("email")))
	params := map[string]any{"role": role}
	fail := func(code int, key string) error {
		return show(c, s, code, view.AdminStaffRoles{Error: adminErrors[key], Email: c.FormValue("email")})
	}
	if !ok {
		return fail(http.StatusUnprocessableEntity, "staff_email")
	}
	if okc, err := k.confirmPasskeyOnly(c, action, auth.TargetAdminUser, id, params, fail); !okc {
		return err
	}
	ctx, cancel := k.timeout(c)
	defer cancel()
	err = st.SetStaffRole(ctx, k.actor(c, s), id, role, email)
	switch {
	case errors.Is(err, manage.ErrOwnRole):
		return fail(http.StatusForbidden, "staff_self")
	case errors.Is(err, manage.ErrLastAdmin):
		return fail(http.StatusForbidden, "staff_last_admin")
	case errors.Is(err, manage.ErrDisabled):
		return fail(http.StatusForbidden, "staff_disabled")
	case errors.Is(err, manage.ErrNotFound):
		return show(c, s, http.StatusNotFound, view.AdminStaffRoles{Error: "Учётка не найдена."})
	case errors.Is(err, manage.ErrNoChange):
		return fail(http.StatusOK, "staff_nochange")
	case errors.Is(err, manage.ErrForbidden):
		return forbidRole(c, s, auth.CapStaff)
	case errors.Is(err, manage.ErrMailOff):
		return fail(http.StatusServiceUnavailable, "staff_mail_off")
	case errors.Is(err, manage.ErrMailFailed):
		okkey := "staff_revoked_nomail"
		if role == auth.RoleAdmin {
			okkey = "staff_granted_nomail"
		}
		return show(c, s, http.StatusOK, view.AdminStaffRoles{Notice: adminNotices[okkey]})
	case err != nil:
		var bad manage.Invalid
		if errors.As(err, &bad) && bad["email"] != "" {
			return fail(http.StatusUnprocessableEntity, "staff_email")
		}
		return err
	}
	okkey := "staff_revoked"
	if role == auth.RoleAdmin {
		okkey = "staff_granted"
	}
	return show(c, s, http.StatusOK, view.AdminStaffRoles{Notice: adminNotices[okkey]})
}
