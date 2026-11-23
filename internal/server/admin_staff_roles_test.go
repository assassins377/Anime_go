package server

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"goanime/internal/auth"
	"goanime/internal/flags"
	"goanime/internal/manage"
)

func roleManagementFlags(roles, passkey bool) flags.File {
	return flags.File{CurrentLevel: "L1", Flags: map[string]flags.Flag{
		"admin_role_management":        {Level: "L3", Default: roles},
		"admin_action_passkey_confirm": {Level: "L3", Default: passkey},
	}}
}

func TestAdminRoleManagementHTTP(t *testing.T) {
	st := &fakeStaff{}
	fp := &fakePasskeys{has: true}
	c, fa := newAdminClientWith(t, false, func(d *Deps) {
		fullAdminDeps(d)
		d.Flags = roleManagementFlags(true, false)
		d.AdminStaff = st
		d.Passkeys = fp
	})
	fp.fa = fa
	fa.hasTOTP = true
	fa.role = auth.RoleAdmin
	c.cookies["hp_admin"] = &http.Cookie{Name: "hp_admin", Value: fa.newTok(true)}

	g := c.do(httptest.NewRequest(http.MethodGet, "/admin/staff/roles", nil))
	if g.Code != 200 || !strings.Contains(g.Body.String(), "Назначить администратором") || !strings.Contains(g.Body.String(), "/static/passkey.js") {
		t.Fatalf("страница: %d", g.Code)
	}
	if !strings.Contains(g.Body.String(), "data-action=\"staff.grant_admin\"") || strings.Contains(g.Body.String()[strings.Index(g.Body.String(), "data-action=\"staff.grant_admin\""):strings.Index(g.Body.String(), "data-action=\"staff.grant_admin\"")+800], `name="code"`) {
		t.Fatal("форма назначения с кодом TOTP")
	}
	csrf := csrfFrom(t, g.Body.String())

	if r := c.post("/admin/staff/2/grant-admin", url.Values{"_csrf": {csrf}, "email": {"mod1@example.com"}}, nil); r.Code != http.StatusForbidden || !strings.Contains(r.Body.String(), "Ключ доступа не подтверждён") {
		t.Fatalf("без ключа: %d", r.Code)
	}
	if len(st.roles) != 0 {
		t.Fatalf("роль без ключа: %v", st.roles)
	}

	if r := c.post("/admin/action-passkey/options", url.Values{"_csrf": {csrf}, "action": {"staff.grant_admin"}, "target_type": {"admin_user"}, "target_id": {"2"}, "params": {`{"role":"admin"}`}}, nil); r.Code != 200 || !strings.Contains(r.Body.String(), "publicKey") {
		t.Fatalf("options: %d %s", r.Code, r.Body.String())
	}
	if r := c.post("/admin/staff/2/grant-admin", url.Values{"_csrf": {csrf}, "email": {"mod1@example.com"}, "credential": {"good"}}, nil); r.Code != 200 || !strings.Contains(r.Body.String(), adminNotices["staff_granted"]) {
		t.Fatalf("назначение: %d %s", r.Code, r.Body.String())
	}
	if len(st.roles) != 1 || st.roles[0] != "admin:2:mod1@example.com" {
		t.Fatalf("вызов: %v", st.roles)
	}

	if r := c.post("/admin/staff/3/revoke-admin", url.Values{"_csrf": {csrf}, "email": {"a2@example.com"}, "credential": {"good"}}, nil); r.Code != 200 || !strings.Contains(r.Body.String(), adminNotices["staff_revoked"]) {
		t.Fatalf("снятие: %d", r.Code)
	}

	st.roleErr = manage.ErrOwnRole
	if r := c.post("/admin/staff/1/revoke-admin", url.Values{"_csrf": {csrf}, "email": {"owner@example.com"}, "credential": {"good"}}, nil); r.Code != http.StatusForbidden || !strings.Contains(r.Body.String(), "свою роль") {
		t.Fatalf("себя: %d", r.Code)
	}
	st.roleErr = manage.ErrLastAdmin
	if r := c.post("/admin/staff/3/revoke-admin", url.Values{"_csrf": {csrf}, "email": {"a2@example.com"}, "credential": {"good"}}, nil); r.Code != http.StatusForbidden || !strings.Contains(r.Body.String(), "последнего") {
		t.Fatalf("последний: %d", r.Code)
	}
	st.roleErr = nil

	if r := c.post("/admin/staff/2/grant-admin", url.Values{"email": {"mod1@example.com"}, "credential": {"good"}}, nil); r.Code != http.StatusForbidden {
		t.Fatalf("без CSRF: %d", r.Code)
	}
}

func TestAdminRoleManagementModeratorForbidden(t *testing.T) {
	c, fa := newAdminClientWith(t, false, func(d *Deps) {
		fullAdminDeps(d)
		d.Flags = roleManagementFlags(true, true)
		if fp, ok := d.Passkeys.(*fakePasskeys); ok {
			fp.has = true
		}
	})
	fa.hasTOTP, fa.role = true, auth.RoleModerator
	csrf := csrfFrom(t, c.do(httptest.NewRequest(http.MethodGet, "/login", nil)).Body.String())
	c.cookies["hp_admin"] = &http.Cookie{Name: "hp_admin", Value: fa.newTok(true)}
	if r := c.do(httptest.NewRequest(http.MethodGet, "/admin/staff/roles", nil)); r.Code != http.StatusForbidden {
		t.Fatalf("GET модератор: %d", r.Code)
	}
	if r := c.post("/admin/staff/2/grant-admin", url.Values{"_csrf": {csrf}, "email": {"x@example.com"}, "credential": {"good"}}, nil); r.Code != http.StatusForbidden {
		t.Fatalf("POST grant модератор: %d", r.Code)
	}
	if r := c.post("/admin/staff/3/revoke-admin", url.Values{"_csrf": {csrf}, "email": {"x@example.com"}, "credential": {"good"}}, nil); r.Code != http.StatusForbidden {
		t.Fatalf("POST revoke модератор: %d", r.Code)
	}
}

func TestAdminRoleManagementFlagOff(t *testing.T) {
	c, fa := newAdminClientWith(t, false, func(d *Deps) {
		fullAdminDeps(d)
		d.Flags = roleManagementFlags(false, true)
	})
	fa.hasTOTP, fa.role = true, auth.RoleAdmin
	c.cookies["hp_admin"] = &http.Cookie{Name: "hp_admin", Value: fa.newTok(true)}
	if r := c.do(httptest.NewRequest(http.MethodGet, "/admin/staff/roles", nil)); r.Code != http.StatusNotFound {
		t.Fatalf("GET при выключенном флаге: %d", r.Code)
	}
	if r := c.post("/admin/staff/2/grant-admin", url.Values{"email": {"x@example.com"}}, nil); r.Code != http.StatusNotFound && r.Code != http.StatusMethodNotAllowed {
		if r.Code != 404 {
			t.Fatalf("POST при выключенном флаге: %d", r.Code)
		}
	}
}

func TestAdminRoleManagementNoPasskey(t *testing.T) {
	c, fa := newAdminClientWith(t, false, func(d *Deps) {
		fullAdminDeps(d)
		d.Flags = roleManagementFlags(true, true)
		d.Passkeys = &fakePasskeys{has: false}
	})
	fa.hasTOTP, fa.role = true, auth.RoleAdmin
	c.cookies["hp_admin"] = &http.Cookie{Name: "hp_admin", Value: fa.newTok(true)}
	csrf := csrfFrom(t, c.do(httptest.NewRequest(http.MethodGet, "/admin/staff/roles", nil)).Body.String())
	r := c.post("/admin/staff/2/grant-admin", url.Values{"_csrf": {csrf}, "email": {"mod1@example.com"}, "credential": {"good"}}, nil)
	if r.Code != http.StatusForbidden || !strings.Contains(r.Body.String(), "Ключи доступа") || !strings.Contains(r.Body.String(), "/admin/passkeys") {
		t.Fatalf("нет ключа: %d %s", r.Code, r.Body.String())
	}
}
