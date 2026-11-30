package server

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/labstack/echo/v5"
	"github.com/labstack/echo/v5/middleware"

	"goanime/web/templates"
	"goanime/web/view"
)

// Возрастной барьер по ADR 0001 / 0084: декларативное подтверждение 18+,
// cookie ~30 дней, значение — HMAC-SHA256 (версия, момент подтверждения, срок).
const (
	AgeCookie       = "age_ok"
	ageCookieLegacy = "v1" // неподписанное значение до ADR 0084: не считается подтверждением
	ageTokenVer     = "v2"
	AgeMaxAge       = 30 * 24 * time.Hour
	ageConfirmSkew  = 2 * time.Minute
	csrfCookie      = "_csrf"
	// ageMACB64Len — raw-url base64 HMAC-SHA256 (32 байта → 43 символа без padding).
	ageMACB64Len = 43
)

var errAgeKey = errors.New("age gate: нет ключа подписи")

// Пути вне барьера: служебные, статика, сама форма и юридические страницы.
var ageExempt = []string{"/livez", "/readyz", "/static/", "/age", "/lang", "/help", "/privacy", "/terms", "/robots.txt", "/sitemap.xml",
	// PWA: манифест, SW и офлайн-страница должны открываться без cookie, иначе установка и fallback зациклятся (ADR 0048).
	"/sw.js", "/manifest.webmanifest", "/offline",
	// Ссылки из писем: только переносят токен в cookie и отправляют на форму (она уже за барьером).
	"/account/invite", "/account/reset", "/account/confirm", "/account/notifications/unsubscribe"}

func ageExemptPath(p string) bool {
	for _, x := range ageExempt {
		if p == x || (strings.HasSuffix(x, "/") && strings.HasPrefix(p, x)) {
			return true
		}
	}
	return false
}

func effectiveAgeKeys(key, prev []byte) (cur, old []byte) {
	cur, old = key, prev
	if len(cur) == 0 && testing.Testing() {
		cur = TestAgeKey
	}
	return cur, old
}

func signAgeToken(key []byte, confirmed, expiry time.Time) (string, error) {
	if len(key) != 32 {
		return "", errAgeKey
	}
	payload := fmt.Sprintf("%s.%d.%d", ageTokenVer, confirmed.UTC().Unix(), expiry.UTC().Unix())
	mac := hmac.New(sha256.New, key)
	_, _ = mac.Write([]byte(payload))
	return payload + "." + base64.RawURLEncoding.EncodeToString(mac.Sum(nil)), nil
}

func splitAgeToken(val string) (payload, macB64 string, ok bool) {
	i := strings.LastIndexByte(val, '.')
	if i <= 0 || i == len(val)-1 {
		return "", "", false
	}
	return val[:i], val[i+1:], true
}

// canonicalUnix принимает только каноничную десятичную запись (как %d):
// без знака «+», без ведущих нулей («0» допустим). Так подпись считается
// по тем же байтам, что и выдал signAgeToken; уже выданные cookie не ломаются.
func canonicalUnix(s string) (int64, bool) {
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil || strconv.FormatInt(n, 10) != s {
		return 0, false
	}
	return n, true
}

func verifyAgeToken(keys [][]byte, val string, now time.Time) bool {
	if val == "" || val == ageCookieLegacy {
		return false
	}
	payload, macB64, ok := splitAgeToken(val)
	if !ok || !strings.HasPrefix(payload, ageTokenVer+".") {
		return false
	}
	parts := strings.Split(payload, ".")
	if len(parts) != 3 || parts[0] != ageTokenVer {
		return false
	}
	confUnix, ok1 := canonicalUnix(parts[1])
	expUnix, ok2 := canonicalUnix(parts[2])
	if !ok1 || !ok2 {
		return false
	}
	confirmed := time.Unix(confUnix, 0).UTC()
	expiry := time.Unix(expUnix, 0).UTC()
	now = now.UTC()
	if !now.Before(expiry) {
		return false
	}
	if confirmed.After(now.Add(ageConfirmSkew)) {
		return false
	}
	if expiry.After(confirmed.Add(AgeMaxAge + time.Minute)) {
		return false
	}
	if len(macB64) != ageMACB64Len {
		return false
	}
	mac, err := base64.RawURLEncoding.Strict().DecodeString(macB64)
	if err != nil || len(mac) != sha256.Size {
		return false
	}
	okMAC := false
	for _, key := range keys {
		if len(key) != 32 {
			continue
		}
		h := hmac.New(sha256.New, key)
		_, _ = h.Write([]byte(payload))
		if hmac.Equal(h.Sum(nil), mac) {
			okMAC = true
		}
	}
	return okMAC
}

type ageBarrier struct {
	key, prev []byte
}

func (a ageBarrier) keys() [][]byte {
	cur, old := effectiveAgeKeys(a.key, a.prev)
	out := make([][]byte, 0, 2)
	if len(cur) == 32 {
		out = append(out, cur)
	}
	if len(old) == 32 {
		out = append(out, old)
	}
	return out
}

func (a ageBarrier) confirmed(c *echo.Context) bool {
	ck, err := c.Cookie(AgeCookie)
	if err != nil {
		return false
	}
	return verifyAgeToken(a.keys(), ck.Value, time.Now())
}

func (a ageBarrier) issue(now time.Time) (string, error) {
	cur, _ := effectiveAgeKeys(a.key, a.prev)
	return signAgeToken(cur, now, now.Add(AgeMaxAge))
}

// SafeNext принимает только локальный путь ("/..."), иначе "/". Защищает от open redirect.
func SafeNext(next string) string {
	if len(next) == 0 || len(next) > 512 || next[0] != '/' || strings.HasPrefix(next, "//") || strings.ContainsAny(next, "\\\r\n\t") {
		return "/"
	}
	u, err := url.Parse(next)
	if err != nil || u.Scheme != "" || u.Host != "" || u.User != nil || strings.HasPrefix(next, "/age") {
		return "/"
	}
	return next
}

// ageGate: без подтверждения GET/HEAD → 303 на /age?next=…, прочие методы → 403.
func ageGate(a ageBarrier) echo.MiddlewareFunc {
	return func(next echo.HandlerFunc) echo.HandlerFunc {
		return func(c *echo.Context) error {
			r := c.Request()
			if ageExemptPath(r.URL.Path) || a.confirmed(c) {
				return next(c)
			}
			if r.Method != http.MethodGet { // HEAD уже переведён в GET (headAsGet)
				return echo.NewHTTPError(http.StatusForbidden, "")
			}
			c.Response().Header().Set("Cache-Control", "no-store")
			c.Response().Header().Add("Vary", "Cookie")
			// Закрытые ресурсы (/media/): загрузка картинкой → 403, переход в браузере → 303 на /age.
			if strings.HasPrefix(r.URL.Path, "/media/") && !isNavigation(r) {
				return echo.NewHTTPError(http.StatusForbidden, "")
			}
			return c.Redirect(http.StatusSeeOther, "/age?next="+url.QueryEscape(SafeNext(r.URL.RequestURI())))
		}
	}
}

func registerAge(e *echo.Echo, vf view.Flags, secure bool, a ageBarrier) {
	csrf := middleware.CSRFWithConfig(middleware.CSRFConfig{
		TokenLookup:    "form:_csrf",
		CookieName:     csrfCookie,
		CookiePath:     "/age",
		CookieHTTPOnly: true,
		CookieSecure:   secure,
		CookieSameSite: http.SameSiteStrictMode,
		CookieMaxAge:   3600,
		ErrorHandler: func(c *echo.Context, err error) error {
			return echo.NewHTTPError(http.StatusForbidden, "")
		},
	})
	show := func(c *echo.Context, nextURL string) error {
		tok, _ := c.Get(middleware.DefaultCSRFConfig.ContextKey).(string)
		c.Response().Header().Set("Cache-Control", "no-store")
		return render(c, http.StatusOK, templates.Age(view.Page{Title: lt(c, "page.age"), Flags: vf, Description: lt(c, "meta.age")}, view.AgePage{Next: nextURL, CSRF: tok}))
	}
	e.GET("/age", func(c *echo.Context) error {
		return show(c, SafeNext(c.QueryParam("next")))
	}, csrf)
	e.POST("/age", func(c *echo.Context) error {
		nextURL := SafeNext(c.FormValue("next"))
		if c.FormValue("confirm") != "yes" {
			return show(c, nextURL)
		}
		val, err := a.issue(time.Now())
		if err != nil {
			return echo.NewHTTPError(http.StatusInternalServerError, "")
		}
		c.SetCookie(&http.Cookie{
			Name: AgeCookie, Value: val, Path: "/", MaxAge: int(AgeMaxAge.Seconds()),
			HttpOnly: true, Secure: secure, SameSite: http.SameSiteLaxMode,
		})
		return c.Redirect(http.StatusSeeOther, nextURL)
	}, csrf)
}
