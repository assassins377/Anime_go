package server

import (
	"net/http"
	"net/url"
	"testing"
)

// ADR 0021: новые критические действия проверяют код так же, как удаление (лимит → 429 и выход;
// CSRF и Origin — до проверки кода).
func TestCriticalReauthThrottleAndOrigin(t *testing.T) {
	for _, p := range []struct {
		path string
		form url.Values
	}{
		{"/admin/viewers/invites", url.Values{"email": {"t@example.com"}}},
		{"/admin/viewers/1/disable", url.Values{}},
		{"/admin/viewers/1/enable", url.Values{}},
		{"/admin/rights/1/approve", url.Values{"anime": {"1"}}},
		{"/admin/anime/1/rights", url.Values{"state": {"approved"}}},
	} {
		c, _ := viewerClient(t, nil)
		login(t, c)
		tok := csrfFrom(t, c.get("/admin").Body.String())
		f := url.Values{"code": {"654321"}}
		for k, v := range p.form {
			f[k] = v
		}
		if r := c.post(p.path, f, nil); r.Code != http.StatusForbidden {
			t.Fatalf("%s без CSRF: %d", p.path, r.Code)
		}
		f.Set("_csrf", tok)
		if r := c.post(p.path, f, map[string]string{"Origin": "https://evil.example"}); r.Code != http.StatusForbidden {
			t.Fatalf("%s чужой Origin: %d", p.path, r.Code)
		}
		f.Set("code", "000000")
		if r := c.post(p.path, f, nil); r.Code != http.StatusTooManyRequests || c.cookies[adminCookieSecure] != nil {
			t.Fatalf("%s лимит: %d", p.path, r.Code)
		}
		if r := c.get("/admin"); r.Header().Get("Location") != "/login" {
			t.Fatalf("%s: после лимита сессия жива", p.path)
		}
	}
}
