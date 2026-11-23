package server

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"goanime/internal/auth"
	"goanime/internal/flags"
)

func actionPasskeyFlags(on bool) flags.File {
	return flags.File{CurrentLevel: "L1", Flags: map[string]flags.Flag{"admin_action_passkey_confirm": {Level: "L3", Default: on}}}
}

func TestAdminActionPasskeyConfirmHTTP(t *testing.T) {
	st := &fakeStaff{}
	fp := &fakePasskeys{has: true}
	c, fa := newAdminClientWith(t, false, func(d *Deps) {
		fullAdminDeps(d)
		d.Flags = actionPasskeyFlags(true)
		d.AdminStaff = st
		d.Passkeys = fp
	})
	fp.fa = fa
	fa.hasTOTP = true
	fa.role = auth.RoleAdmin
	c.cookies["hp_admin"] = &http.Cookie{Name: "hp_admin", Value: fa.newTok(true)}

	g := c.do(httptest.NewRequest(http.MethodGet, "/admin/staff", nil))
	if g.Code != 200 || !strings.Contains(g.Body.String(), "/static/passkey.js") || !strings.Contains(g.Body.String(), "data-action-passkey") {
		t.Fatalf("страница без ключа: %d", g.Code)
	}
	if strings.Contains(g.Body.String(), `name="code"`) && strings.Contains(g.Body.String(), "Код из приложения") {
		// форма создания модератора по-прежнему с кодом — это ожидаемо; форма disable не должна требовать код.
	}
	if strings.Contains(g.Body.String(), `data-action-passkey`) && strings.Contains(g.Body.String(), `name="code"`) {
		// disable forms use credential, create uses code — ok if both present
	}
	body := g.Body.String()
	if strings.Contains(body, `data-action="staff.disable"`) && strings.Contains(body, `name="code"`) {
		// extract disable form roughly
		i := strings.Index(body, `data-action="staff.disable"`)
		j := strings.Index(body[i:], "</form>")
		if j > 0 && strings.Contains(body[i:i+j], `name="code"`) {
			t.Fatal("форма блокировки всё ещё с кодом TOTP")
		}
	}
	csrf := csrfFrom(t, body)

	if r := c.post("/admin/staff/2/disable", url.Values{"_csrf": {csrf}, "code": {"654321"}}, nil); r.Code != http.StatusForbidden || !strings.Contains(r.Body.String(), "Ключ доступа не подтверждён") {
		t.Fatalf("код вместо ключа: %d %s", r.Code, r.Body.String())
	}
	if len(st.toggles) != 0 {
		t.Fatalf("действие выполнено без ключа: %v", st.toggles)
	}

	if r := c.post("/admin/action-passkey/options", url.Values{"action": {"staff.disable"}, "target_type": {"admin_user"}, "target_id": {"2"}, "params": {`{"disabled":true}`}}, nil); r.Code != http.StatusForbidden {
		t.Fatalf("options без CSRF: %d", r.Code)
	}
	opt := c.post("/admin/action-passkey/options", url.Values{"_csrf": {csrf}, "action": {"staff.disable"}, "target_type": {"admin_user"}, "target_id": {"2"}, "params": {`{"disabled":true}`}}, nil)
	if opt.Code != 200 || !strings.Contains(opt.Body.String(), "publicKey") || opt.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("options: %d %s", opt.Code, opt.Body.String())
	}

	if r := c.post("/admin/staff/2/disable", url.Values{"_csrf": {csrf}, "credential": {"good"}}, nil); r.Code != 200 || !strings.Contains(r.Body.String(), adminNotices["staff_disabled"]) {
		t.Fatalf("успех: %d %s", r.Code, r.Body.String())
	}
	if len(st.toggles) != 1 || st.toggles[0] != "disable:2" {
		t.Fatalf("блокировка: %v", st.toggles)
	}
	if r := c.get("/admin"); r.Header().Get("Location") == "/login" {
		t.Fatal("сессия снята после подтверждения")
	}
}

func TestAdminActionPasskeyNoKeyAndFlagOff(t *testing.T) {
	st := &fakeStaff{}
	c, fa := newAdminClientWith(t, false, func(d *Deps) {
		fullAdminDeps(d)
		d.Flags = actionPasskeyFlags(true)
		d.AdminStaff = st
		d.Passkeys = &fakePasskeys{has: false, fa: nil}
	})
	fa.hasTOTP = true
	fa.role = auth.RoleAdmin
	c.cookies["hp_admin"] = &http.Cookie{Name: "hp_admin", Value: fa.newTok(true)}
	csrf := csrfFrom(t, c.do(httptest.NewRequest(http.MethodGet, "/admin/staff", nil)).Body.String())

	r := c.post("/admin/staff/2/disable", url.Values{"_csrf": {csrf}, "credential": {"good"}}, nil)
	if r.Code != http.StatusForbidden || !strings.Contains(r.Body.String(), "Ключи доступа") || !strings.Contains(r.Body.String(), "/admin/passkeys") {
		t.Fatalf("без ключа: %d %s", r.Code, r.Body.String())
	}
	if len(st.toggles) != 0 {
		t.Fatal("блокировка без ключа")
	}
	opt := c.post("/admin/action-passkey/options", url.Values{"_csrf": {csrf}, "action": {"staff.disable"}, "target_type": {"admin_user"}, "target_id": {"2"}, "params": {`{"disabled":true}`}}, nil)
	if opt.Code != http.StatusConflict || !strings.Contains(opt.Body.String(), `"error":"no_passkey"`) {
		t.Fatalf("options без ключа: %d %s", opt.Code, opt.Body.String())
	}

	// Флаг выключен — прежнее подтверждение кодом, маршрут options отсутствует.
	st2 := &fakeStaff{}
	c2, fa2 := newAdminClientWith(t, false, func(d *Deps) {
		fullAdminDeps(d)
		d.Flags = actionPasskeyFlags(false)
		d.AdminStaff = st2
	})
	fa2.hasTOTP = true
	fa2.role = auth.RoleAdmin
	c2.cookies["hp_admin"] = &http.Cookie{Name: "hp_admin", Value: fa2.newTok(true)}
	tok := csrfFrom(t, c2.do(httptest.NewRequest(http.MethodGet, "/admin/staff", nil)).Body.String())
	if r := c2.post("/admin/action-passkey/options", url.Values{"_csrf": {tok}, "action": {"staff.disable"}, "target_type": {"admin_user"}, "target_id": {"2"}, "params": {`{"disabled":true}`}}, nil); r.Code != http.StatusNotFound && r.Code != http.StatusMethodNotAllowed {
		// Echo может отдать 404
		if r.Code != 404 {
			t.Fatalf("options при выключенном флаге: %d", r.Code)
		}
	}
	page := c2.do(httptest.NewRequest(http.MethodGet, "/admin/staff", nil)).Body.String()
	if strings.Contains(page, "data-action-passkey") || strings.Contains(page, "/static/passkey.js") {
		t.Fatal("форма ключа при выключенном флаге")
	}
	if r := c2.post("/admin/staff/2/disable", url.Values{"_csrf": {tok}, "code": {"654321"}}, nil); r.Code != 200 || !strings.Contains(r.Body.String(), adminNotices["staff_disabled"]) {
		t.Fatalf("код при выключенном флаге: %d", r.Code)
	}
	if len(st2.toggles) != 1 {
		t.Fatalf("блокировка кодом: %v", st2.toggles)
	}
}

func TestAdminActionPasskeyThrottleKeepsSession(t *testing.T) {
	st := &fakeStaff{}
	fp := &fakePasskeys{has: true}
	c, fa := newAdminClientWith(t, false, func(d *Deps) {
		fullAdminDeps(d)
		d.Flags = actionPasskeyFlags(true)
		d.AdminStaff = st
		d.Passkeys = fp
	})
	fp.fa = fa
	fa.hasTOTP = true
	fa.role = auth.RoleAdmin
	c.cookies["hp_admin"] = &http.Cookie{Name: "hp_admin", Value: fa.newTok(true)}
	csrf := csrfFrom(t, c.do(httptest.NewRequest(http.MethodGet, "/admin/staff", nil)).Body.String())
	r := c.post("/admin/staff/2/disable", url.Values{"_csrf": {csrf}, "credential": {"throttle"}}, nil)
	if r.Code != http.StatusTooManyRequests || r.Header().Get("Retry-After") == "" {
		t.Fatalf("лимит: %d", r.Code)
	}
	if c.cookies["hp_admin"] == nil {
		t.Fatal("сессия снята при лимите ключа")
	}
	if len(st.toggles) != 0 {
		t.Fatal("действие при лимите")
	}
}
