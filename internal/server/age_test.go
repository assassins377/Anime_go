package server

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"
)

func raw(t *testing.T, r *http.Request) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	New(deps()).ServeHTTP(rec, r)
	return rec
}

func TestAgeGateRedirectsWithoutCookie(t *testing.T) {
	for _, p := range []string{"/", "/catalog?kind=ova", "/anime/lantern", "/anime/no-such", "/nope", "/genres"} {
		for _, m := range []string{http.MethodGet, http.MethodHead} {
			rec := raw(t, httptest.NewRequest(m, p, nil))
			if rec.Code != http.StatusSeeOther {
				t.Errorf("%s %s: %d", m, p, rec.Code)
				continue
			}
			want := "/age?next=" + url.QueryEscape(p)
			if loc := rec.Header().Get("Location"); loc != want {
				t.Errorf("%s: Location %q, ждали %q", p, loc, want)
			}
			if strings.Contains(rec.Body.String(), "Фонарь") {
				t.Errorf("%s: контент каталога до подтверждения", p)
			}
		}
	}
}

func TestAgeExemptPaths(t *testing.T) {
	for _, p := range []string{"/livez", "/age", "/help", "/privacy", "/terms"} {
		if c := raw(t, httptest.NewRequest(http.MethodGet, p, nil)).Code; c != http.StatusOK {
			t.Errorf("%s: %d", p, c)
		}
	}
}

func TestAgePostWithoutCookieForbidden(t *testing.T) {
	r := httptest.NewRequest(http.MethodPost, "/catalog", nil)
	if c := raw(t, r).Code; c != http.StatusForbidden {
		t.Fatalf("POST без подтверждения: %d", c)
	}
}

// confirm проходит GET /age (cookie и токен CSRF), затем POST /age.
func confirm(t *testing.T, next string, withToken bool, extra url.Values) *httptest.ResponseRecorder {
	t.Helper()
	g := raw(t, httptest.NewRequest(http.MethodGet, "/age?next="+url.QueryEscape(next), nil))
	if g.Code != 200 {
		t.Fatalf("GET /age: %d", g.Code)
	}
	b := g.Body.String()
	i := strings.Index(b, `name="_csrf" value="`)
	if i < 0 {
		t.Fatal("нет поля _csrf")
	}
	tok := b[i+len(`name="_csrf" value="`):]
	tok = tok[:strings.Index(tok, `"`)]
	form := url.Values{"next": {next}, "confirm": {"yes"}}
	for k, v := range extra {
		form[k] = v
	}
	if withToken {
		form.Set("_csrf", tok)
	}
	r := httptest.NewRequest(http.MethodPost, "/age", strings.NewReader(form.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	for _, c := range g.Result().Cookies() {
		r.AddCookie(c)
	}
	return raw(t, r)
}

func TestAgeConfirmFlow(t *testing.T) {
	rec := confirm(t, "/catalog?kind=ova", true, nil)
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/catalog?kind=ova" {
		t.Fatalf("%d %q", rec.Code, rec.Header().Get("Location"))
	}
	var ck *http.Cookie
	for _, c := range rec.Result().Cookies() {
		if c.Name == AgeCookie {
			ck = c
		}
	}
	if ck == nil || !ck.HttpOnly || ck.MaxAge != 30*24*3600 || ck.SameSite != http.SameSiteLaxMode || ck.Path != "/" {
		t.Fatalf("cookie: %+v", ck)
	}
	if ck.Value == ageCookieLegacy || !strings.HasPrefix(ck.Value, ageTokenVer+".") {
		t.Fatalf("ожидали подписанное v2, получили %q", ck.Value)
	}
	r := httptest.NewRequest(http.MethodGet, "/catalog", nil)
	r.AddCookie(ck)
	if c := raw(t, r).Code; c != 200 {
		t.Fatalf("с cookie: %d", c)
	}
}

func TestAgeUnsignedLegacyRejected(t *testing.T) {
	r := httptest.NewRequest(http.MethodGet, "/catalog", nil)
	r.AddCookie(&http.Cookie{Name: AgeCookie, Value: ageCookieLegacy})
	rec := raw(t, r)
	if rec.Code != http.StatusSeeOther || !strings.HasPrefix(rec.Header().Get("Location"), "/age") {
		t.Fatalf("старое v1 должно быть как отсутствие подтверждения: %d %s", rec.Code, rec.Header().Get("Location"))
	}
}

func TestAgeForgedAndTamperedRejected(t *testing.T) {
	now := time.Now()
	good, err := signAgeToken(TestAgeKey, now, now.Add(AgeMaxAge))
	if err != nil {
		t.Fatal(err)
	}
	tampered := good[:len(good)-2] + "aa"
	otherKey := []byte("ffffffffffffffffffffffffffffffff")
	forged, err := signAgeToken(otherKey, now, now.Add(AgeMaxAge))
	if err != nil {
		t.Fatal(err)
	}
	expired, err := signAgeToken(TestAgeKey, now.Add(-AgeMaxAge-time.Hour), now.Add(-time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	for _, val := range []string{"", "v1", "v2.1.2", "v2.1.2.not-a-mac", tampered, forged, expired, "garbage"} {
		r := httptest.NewRequest(http.MethodGet, "/catalog", nil)
		if val != "" {
			r.AddCookie(&http.Cookie{Name: AgeCookie, Value: val})
		}
		rec := raw(t, r)
		if rec.Code != http.StatusSeeOther {
			t.Errorf("value %q: код %d, ждали 303", val, rec.Code)
		}
	}
}

func TestAgeRotatedKeyAccepted(t *testing.T) {
	oldKey := []byte("abcdef0123456789abcdef0123456789")
	now := time.Now()
	val, err := signAgeToken(oldKey, now, now.Add(AgeMaxAge))
	if err != nil {
		t.Fatal(err)
	}
	d := deps()
	d.AgeKey = TestAgeKey
	d.AgeKeyPrevious = oldKey
	r := httptest.NewRequest(http.MethodGet, "/catalog", nil)
	r.AddCookie(&http.Cookie{Name: AgeCookie, Value: val})
	rec := httptest.NewRecorder()
	New(d).ServeHTTP(rec, r)
	if rec.Code != 200 {
		t.Fatalf("cookie предыдущего ключа: %d", rec.Code)
	}
	// без предыдущего ключа — отказ
	d.AgeKeyPrevious = nil
	rec = httptest.NewRecorder()
	New(d).ServeHTTP(rec, r)
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("без предыдущего ключа ждали 303, получили %d", rec.Code)
	}
}

func TestVerifyAgeTokenExpiryAndFormat(t *testing.T) {
	now := time.Date(2026, 11, 30, 0, 0, 0, 0, time.UTC)
	keys := [][]byte{TestAgeKey}
	ok, err := signAgeToken(TestAgeKey, now, now.Add(AgeMaxAge))
	if err != nil {
		t.Fatal(err)
	}
	if !verifyAgeToken(keys, ok, now.Add(time.Hour)) {
		t.Fatal("свежий токен отклонён")
	}
	if verifyAgeToken(keys, ok, now.Add(AgeMaxAge+time.Second)) {
		t.Fatal("истёкший токен принят")
	}
	if verifyAgeToken(keys, ageCookieLegacy, now) {
		t.Fatal("v1 принят")
	}
	if verifyAgeToken(nil, ok, now) {
		t.Fatal("без ключей принят")
	}
}

const ageMACAlphabet = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-_"

func signAgePayload(payload string) string {
	m := hmac.New(sha256.New, TestAgeKey)
	_, _ = m.Write([]byte(payload))
	return payload + "." + base64.RawURLEncoding.EncodeToString(m.Sum(nil))
}

// TestVerifyAgeTokenLastCharStrict — для случайных валидных токенов принимается
// только канонический последний символ MAC; остальные 63 отвергаются (Strict).
func TestVerifyAgeTokenLastCharStrict(t *testing.T) {
	now := time.Now().UTC()
	keys := [][]byte{TestAgeKey}
	for i := 0; i < 32; i++ {
		conf := now.Add(-time.Duration(i) * time.Second)
		tok, err := signAgeToken(TestAgeKey, conf, conf.Add(AgeMaxAge))
		if err != nil {
			t.Fatal(err)
		}
		if !verifyAgeToken(keys, tok, now) {
			t.Fatalf("выданный токен отклонён (i=%d)", i)
		}
		last := tok[len(tok)-1]
		accepted := 0
		for _, c := range ageMACAlphabet {
			alt := tok[:len(tok)-1] + string(c)
			if !verifyAgeToken(keys, alt, now) {
				continue
			}
			accepted++
			if byte(c) != last {
				t.Errorf("i=%d: принят чужой последний символ (исходный не совпал)", i)
			}
		}
		if accepted != 1 {
			t.Errorf("i=%d: принятых последних символов %d, ждали 1", i, accepted)
		}
	}
}

// TestVerifyAgeTokenIssuedStaysValid — кодировщик пишет каноничные unix (%d) и
// raw-url MAC длиной 43; такие токены остаются валидны, переподтверждение не нужно.
func TestVerifyAgeTokenIssuedStaysValid(t *testing.T) {
	now := time.Date(2026, 11, 30, 0, 0, 0, 0, time.UTC)
	tok, err := signAgeToken(TestAgeKey, now, now.Add(AgeMaxAge))
	if err != nil {
		t.Fatal(err)
	}
	payload, macB64, ok := splitAgeToken(tok)
	if !ok {
		t.Fatal("не разобрали токен кодировщика")
	}
	parts := strings.Split(payload, ".")
	if len(parts) != 3 || parts[0] != ageTokenVer {
		t.Fatalf("неожиданный payload")
	}
	conf, err1 := strconv.ParseInt(parts[1], 10, 64)
	exp, err2 := strconv.ParseInt(parts[2], 10, 64)
	if err1 != nil || err2 != nil {
		t.Fatal(err1, err2)
	}
	if strconv.FormatInt(conf, 10) != parts[1] || strconv.FormatInt(exp, 10) != parts[2] {
		t.Fatal("кодировщик выдал неканоничные unix-поля")
	}
	if parts[1] != fmt.Sprintf("%d", now.Unix()) || parts[2] != fmt.Sprintf("%d", now.Add(AgeMaxAge).Unix()) {
		t.Fatal("unix в токене не совпал с каноничной записью кодировщика")
	}
	if len(macB64) != ageMACB64Len {
		t.Fatalf("длина MAC %d, ждали %d", len(macB64), ageMACB64Len)
	}
	// повторное кодирование того же MAC даёт ту же строку (канонический raw-url)
	raw, err := base64.RawURLEncoding.Strict().DecodeString(macB64)
	if err != nil || len(raw) != sha256.Size {
		t.Fatalf("MAC кодировщика не проходит Strict: %v", err)
	}
	if enc := base64.RawURLEncoding.EncodeToString(raw); enc != macB64 {
		t.Fatal("MAC кодировщика не каноничен")
	}
	if !verifyAgeToken([][]byte{TestAgeKey}, tok, now.Add(time.Hour)) {
		t.Fatal("токен текущего кодировщика отклонён: переподтверждение не должно требоваться")
	}
}

func TestVerifyAgeTokenRejectsNonCanonicalUnix(t *testing.T) {
	now := time.Date(2026, 11, 30, 0, 0, 0, 0, time.UTC)
	conf, exp := now.Unix(), now.Add(AgeMaxAge).Unix()
	keys := [][]byte{TestAgeKey}
	good := signAgePayload(fmt.Sprintf("v2.%d.%d", conf, exp))
	if !verifyAgeToken(keys, good, now.Add(time.Hour)) {
		t.Fatal("каноничный payload с валидным MAC отклонён")
	}
	for _, payload := range []string{
		fmt.Sprintf("v2.+%d.%d", conf, exp),
		fmt.Sprintf("v2.%d.+%d", conf, exp),
		fmt.Sprintf("v2.0%d.%d", conf, exp),
		fmt.Sprintf("v2.%d.0%d", conf, exp),
	} {
		tok := signAgePayload(payload)
		if verifyAgeToken(keys, tok, now.Add(time.Hour)) {
			t.Errorf("принят неканоничный unix в payload")
		}
	}
}

func TestAgeCSRFRequired(t *testing.T) {
	if c := confirm(t, "/", false, nil).Code; c != http.StatusForbidden {
		t.Fatalf("без CSRF: %d", c)
	}
	if c := confirm(t, "/", false, url.Values{"_csrf": {"forged"}}).Code; c != http.StatusForbidden {
		t.Fatalf("поддельный CSRF: %d", c)
	}
}

func TestAgeNoConfirmShowsFormAgain(t *testing.T) {
	rec := confirm(t, "/", true, url.Values{"confirm": {"no"}})
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "Мне есть 18") {
		t.Fatalf("%d", rec.Code)
	}
	for _, c := range rec.Result().Cookies() {
		if c.Name == AgeCookie {
			t.Fatal("cookie выдан без подтверждения")
		}
	}
}

func TestSafeNext(t *testing.T) {
	for in, want := range map[string]string{
		"/catalog?kind=ova":            "/catalog?kind=ova",
		"https://evil.com/":            "/",
		"//evil.com":                   "/",
		"/\\evil.com":                  "/",
		"":                             "/",
		"javascript:alert(1)":          "/",
		"/age?next=/x":                 "/",
		"catalog":                      "/",
		"/a\r\nSet-Cookie:x":           "/",
		"/" + strings.Repeat("a", 600): "/",
	} {
		if got := SafeNext(in); got != want {
			t.Errorf("SafeNext(%q) = %q, ждали %q", in, got, want)
		}
	}
	if loc := confirm(t, "https://evil.com/", true, nil).Header().Get("Location"); loc != "/" {
		t.Fatalf("внешний next: %q", loc)
	}
}
