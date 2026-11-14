package server

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"goanime/internal/auth"
)

func TestModerationAuthzAndCSRF(t *testing.T) {
	c, fa := newAdminClientWith(t, false, fullAdminDeps)
	fa.hasTOTP = true

	// Гость без сессии — не видит очереди.
	if r := c.do(httptest.NewRequest(http.MethodGet, "/admin/reports", nil)); r.Code == http.StatusOK {
		t.Fatalf("гость увидел очередь жалоб: %d", r.Code)
	}

	fa.role = auth.RoleModerator
	c.cookies["hp_admin"] = &http.Cookie{Name: "hp_admin", Value: fa.newTok(true)}
	for _, path := range []string{"/admin/reports", "/admin/sanctions", "/admin/appeals", "/admin/episode-comments", "/admin/article-comments"} {
		r := c.do(httptest.NewRequest(http.MethodGet, path, nil))
		if r.Code != http.StatusOK {
			body := r.Body.String()
			if len(body) > 240 {
				body = body[:240]
			}
			t.Errorf("модератор %s: %d %s", path, r.Code, body)
		}
	}
	for _, path := range []string{"/admin/articles", "/admin/viewers", "/admin/staff"} {
		r := c.do(httptest.NewRequest(http.MethodGet, path, nil))
		if r.Code != http.StatusForbidden {
			t.Errorf("модератор не должен видеть %s: %d", path, r.Code)
		}
	}

	if r := c.post("/admin/reports/1/resolve", url.Values{"note": {"ok"}}, nil); r.Code != http.StatusForbidden {
		t.Errorf("без CSRF resolve: %d", r.Code)
	}

	fa.role = auth.RoleAdmin
	c.cookies["hp_admin"] = &http.Cookie{Name: "hp_admin", Value: fa.newTok(true)}
	g := c.do(httptest.NewRequest(http.MethodGet, "/admin/staff", nil))
	if g.Code != http.StatusOK {
		t.Fatalf("admin staff: %d", g.Code)
	}
	if r := c.post("/admin/staff/2/disable", url.Values{}, nil); r.Code != http.StatusForbidden {
		t.Errorf("disable без CSRF: %d", r.Code)
	}
	csrf := csrfFrom(t, g.Body.String())
	if r := c.post("/admin/staff/2/disable", url.Values{"_csrf": {csrf}}, nil); r.Header().Get("Location") != "/admin/staff?e=code" {
		// без кода — редирект за повторным кодом
		if r.Code == http.StatusOK {
			t.Errorf("disable без TOTP принят: %d", r.Code)
		}
	}
}
