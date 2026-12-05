package server

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"goanime/internal/flags"
	"goanime/internal/oauth"
	"goanime/internal/viewer"
)

// fakeOAuthClient — провайдер без сети: принимает только код "good" и проверяет PKCE.
type fakeOAuthClient struct {
	p   oauth.Provider
	iss string
	mu  sync.Mutex
	ch  map[string]string // state → code_challenge
	sub string
}

func (f *fakeOAuthClient) Provider() oauth.Provider { return f.p }
func (f *fakeOAuthClient) AuthURL(_ context.Context, state, challenge, nonce string) (string, error) {
	f.mu.Lock()
	f.ch[state] = challenge
	f.mu.Unlock()
	return "https://idp.example/auth?" + url.Values{"state": {state}, "code_challenge": {challenge}, "code_challenge_method": {"S256"}, "nonce": {nonce}}.Encode(), nil
}
func (f *fakeOAuthClient) Exchange(_ context.Context, cb oauth.Callback) (oauth.Identity, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if cb.Code != "good" || f.ch[cb.State] != oauth.Challenge(cb.Verifier) || cb.Nonce == "" {
		return oauth.Identity{}, oauth.ErrProvider
	}
	return oauth.Identity{Provider: f.p, Subject: f.sub, Email: "new@example.com", EmailVerified: true}, nil
}
func (f *fakeOAuthClient) CheckIssuer(iss string) bool { return iss == "" || iss == f.iss }

// fakeOAuth — ViewerOAuth в памяти: state одноразовый, привязан к cookie браузера и провайдеру.
type fakeOAuth struct {
	fv      *fakeViewers
	mu      sync.Mutex
	n       int
	states  map[string]viewer.OAuthBegin
	prov    map[string]oauth.Provider
	known   map[string]string // subject → email существующего зрителя
	banned  bool
	pending map[string]bool
}

func (f *fakeOAuth) OAuthStart(_ context.Context, p oauth.Provider, purpose, _, next, _ string) (viewer.OAuthBegin, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.n++
	s := strings.Repeat("s", 40) + string(rune('a'+f.n))
	b := viewer.OAuthBegin{State: s, Verifier: strings.Repeat("v", 43) + string(rune('a'+f.n)), Nonce: "n" + s, Binding: "b" + s}
	f.states[s], f.prov[s] = b, p
	_ = purpose
	_ = next
	return b, nil
}
func (f *fakeOAuth) OAuthConsume(_ context.Context, p oauth.Provider, state, binding string) (viewer.OAuthState, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	b, ok := f.states[state]
	pr := f.prov[state]
	delete(f.states, state)
	if !ok || binding == "" || b.Binding != binding || pr != p {
		return viewer.OAuthState{}, viewer.ErrOAuthState
	}
	return viewer.OAuthState{Provider: p, Purpose: viewer.PurposeLogin, Verifier: b.Verifier, Nonce: b.Nonce}, nil
}
func (f *fakeOAuth) OAuthFinish(_ context.Context, st viewer.OAuthState, id oauth.Identity, _ string, openReg bool) (viewer.OAuthOutcome, error) {
	if id.Provider != st.Provider {
		return viewer.OAuthOutcome{}, viewer.ErrOAuthState
	}
	if f.banned {
		return viewer.OAuthOutcome{}, viewer.LoginBanned{Reason: "спам"}
	}
	if e, ok := f.known[id.Subject]; ok {
		f.fv.mu.Lock()
		t := f.fv.tok()
		f.fv.sessions[t] = e
		f.fv.mu.Unlock()
		return viewer.OAuthOutcome{Kind: "login", Session: t}, nil
	}
	if !openReg {
		return viewer.OAuthOutcome{}, viewer.ErrOAuthInviteOnly
	}
	f.mu.Lock()
	f.pending["p-"+id.Subject] = true
	f.mu.Unlock()
	return viewer.OAuthOutcome{Kind: "signup", Pending: "p-" + id.Subject}, nil
}
func (f *fakeOAuth) OAuthPendingInfo(_ context.Context, tok string) (viewer.OAuthPending, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if !f.pending[tok] {
		return viewer.OAuthPending{}, viewer.ErrToken
	}
	return viewer.OAuthPending{Provider: oauth.Google, Email: "new@example.com", Verified: true}, nil
}
func (f *fakeOAuth) OAuthSignup(_ context.Context, tok, _ string) (string, string, error) {
	f.mu.Lock()
	ok := f.pending[tok]
	delete(f.pending, tok)
	f.mu.Unlock()
	if !ok {
		return "", "", viewer.ErrToken
	}
	f.fv.add("new@example.com", "")
	f.fv.mu.Lock()
	defer f.fv.mu.Unlock()
	t := f.fv.tok()
	f.fv.sessions[t] = "new@example.com"
	return t, "", nil
}
func (f *fakeOAuth) OAuthIdentities(context.Context, string) ([]viewer.OAuthLinked, bool, error) {
	return []viewer.OAuthLinked{{Provider: oauth.Google, Email: "a@gmail.example", Since: time.Unix(0, 0)}}, true, nil
}
func (f *fakeOAuth) OAuthReauth(context.Context, string, string) error { return nil }
func (f *fakeOAuth) OAuthUnlink(context.Context, string, string, oauth.Provider) error {
	return viewer.ErrOAuthLastMethod
}

func oauthFlags(on bool) flags.File {
	return flags.File{CurrentLevel: "L4", Flags: map[string]flags.Flag{
		"oauth_login": {Level: "L4", Default: on}, "auth_ui": {Default: true}, "open_registration": {Default: true},
	}}
}

func oauthClient(t *testing.T, on, keys bool) (*adminClient, *fakeViewers, *fakeOAuth, *fakeOAuthClient) {
	t.Helper()
	fo := &fakeOAuth{states: map[string]viewer.OAuthBegin{}, prov: map[string]oauth.Provider{}, known: map[string]string{}, pending: map[string]bool{}}
	g := &fakeOAuthClient{p: oauth.Google, iss: "https://accounts.google.com", ch: map[string]string{}, sub: "g-1"}
	y := &fakeOAuthClient{p: oauth.Yandex, ch: map[string]string{}, sub: "y-1"}
	c, fv := viewerClient(t, func(d *Deps) {
		d.Flags = oauthFlags(on)
		d.ViewerOAuth = fo
		if keys {
			d.OAuth = oauth.Set{oauth.Google: g, oauth.Yandex: y}
		}
	})
	fo.fv = fv
	return c, fv, fo, g
}

// start — нажатие кнопки на странице входа; возвращает state из адреса провайдера.
func oauthStart(t *testing.T, c *adminClient, p string) string {
	t.Helper()
	g := c.get("/account/login")
	r := c.post("/account/oauth/"+p+"/start", url.Values{"_csrf": {csrfFrom(t, g.Body.String())}}, nil)
	if r.Code != http.StatusSeeOther {
		t.Fatalf("start %s: %d %s", p, r.Code, r.Body.String())
	}
	u, err := url.Parse(r.Header().Get("Location"))
	if err != nil || u.Host != "idp.example" || u.Query().Get("code_challenge_method") != "S256" || len(u.Query().Get("code_challenge")) != 43 {
		t.Fatalf("адрес провайдера: %s", r.Header().Get("Location"))
	}
	ck := c.cookies[oauthBindSecure]
	if ck == nil || !ck.HttpOnly || !ck.Secure || ck.SameSite != http.SameSiteLaxMode || ck.Path != "/" {
		t.Fatalf("cookie привязки: %+v", ck)
	}
	return u.Query().Get("state")
}

func loc(r interface{ Header() http.Header }) string { return r.Header().Get("Location") }

func TestOAuthNoRoutesWhenOffOrNoKeys(t *testing.T) {
	for _, tc := range []struct {
		name     string
		on, keys bool
	}{{"флаг выключен", false, true}, {"нет ключей", true, false}} {
		t.Run(tc.name, func(t *testing.T) {
			c, _, _, _ := oauthClient(t, tc.on, tc.keys)
			g := c.get("/account/login")
			if strings.Contains(g.Body.String(), "/account/oauth/") {
				t.Fatal("кнопки входа через сервисы показаны")
			}
			tok := csrfFrom(t, g.Body.String())
			for _, p := range []string{"/account/oauth/google/start", "/account/oauth/yandex/start", "/account/oauth/google/link", oauthCompletePath} {
				if r := c.post(p, url.Values{"_csrf": {tok}}, nil); r.Code != http.StatusNotFound {
					t.Errorf("POST %s → %d", p, r.Code)
				}
			}
			for _, p := range []string{oauth.CallbackPath(oauth.Google) + "?state=x&code=good", oauth.CallbackPath(oauth.VK), oauthCompletePath} {
				if r := c.get(p); r.Code != http.StatusNotFound {
					t.Errorf("GET %s → %d", p, r.Code)
				}
			}
		})
	}
}

func TestOAuthOnlyConfiguredProviders(t *testing.T) {
	c, _, _, _ := oauthClient(t, true, true)
	b := c.get("/account/login").Body.String()
	if !strings.Contains(b, `action="/account/oauth/google/start"`) || !strings.Contains(b, `action="/account/oauth/yandex/start"`) || strings.Contains(b, "/account/oauth/vk/") {
		t.Fatal("кнопки не соответствуют провайдерам с ключами")
	}
	if r := c.get(oauth.CallbackPath(oauth.VK) + "?state=x&code=good"); r.Code != http.StatusNotFound {
		t.Fatalf("VK без ключей: %d", r.Code)
	}
}

func TestOAuthCallbackNegative(t *testing.T) {
	cb := oauth.CallbackPath(oauth.Google)
	gIss := "&iss=" + url.QueryEscape("https://accounts.google.com")
	cases := []struct {
		name string
		run  func(c *adminClient) string // путь возврата
		want string
	}{
		{"неизвестный state", func(c *adminClient) string { oauthStart(t, c, "google"); return cb + "?state=forged&code=good" }, "state"},
		{"нет cookie браузера", func(c *adminClient) string {
			st := oauthStart(t, c, "google")
			delete(c.cookies, oauthBindSecure)
			return cb + "?state=" + st + "&code=good"
		}, "state"},
		{"mix-up: state Google на возврате Яндекса", func(c *adminClient) string {
			return oauth.CallbackPath(oauth.Yandex) + "?state=" + oauthStart(t, c, "google") + "&code=good"
		}, "state"},
		{"mix-up по iss", func(c *adminClient) string {
			return cb + "?state=" + oauthStart(t, c, "google") + "&code=good&iss=" + url.QueryEscape("https://evil.example")
		}, "state"},
		{"нет кода", func(c *adminClient) string { return cb + "?state=" + oauthStart(t, c, "google") + gIss }, "state"},
		{"отказ у провайдера", func(c *adminClient) string {
			return cb + "?state=" + oauthStart(t, c, "google") + "&error=access_denied"
		}, "cancel"},
		{"неверный код", func(c *adminClient) string { return cb + "?state=" + oauthStart(t, c, "google") + "&code=bad" + gIss }, "failed"},
		{"повтор state и кода", func(c *adminClient) string {
			st := oauthStart(t, c, "google")
			bind := c.cookies[oauthBindSecure]
			if r := c.get(cb + "?state=" + st + "&code=bad"); loc(r) != "/account/login?oauth=failed" {
				t.Fatalf("первый возврат: %s", loc(r))
			}
			c.cookies[oauthBindSecure] = bind
			return cb + "?state=" + st + "&code=good"
		}, "state"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c, _, fo, _ := oauthClient(t, true, true)
			fo.known["g-1"] = "a@example.com"
			path := tc.run(c)
			r := c.get(path)
			if r.Code != http.StatusSeeOther || loc(r) != "/account/login?oauth="+tc.want {
				t.Fatalf("%s → %d %s, ждали %s", path, r.Code, loc(r), tc.want)
			}
			if _, ok := c.cookies[viewerCookieSecure]; ok {
				t.Fatal("выдана сессия")
			}
			if r.Header().Get("Referrer-Policy") != "no-referrer" || !strings.Contains(r.Header().Get("Cache-Control"), "no-store") {
				t.Fatalf("заголовки %v", r.Header())
			}
		})
	}
	t.Run("без CSRF", func(t *testing.T) {
		c, _, _, _ := oauthClient(t, true, true)
		if r := c.post("/account/oauth/google/start", url.Values{}, nil); r.Code != http.StatusForbidden {
			t.Fatalf("start без CSRF: %d", r.Code)
		}
	})
	t.Run("санкция", func(t *testing.T) {
		c, _, fo, _ := oauthClient(t, true, true)
		fo.banned = true
		st := oauthStart(t, c, "google")
		if r := c.get(cb + "?state=" + st + "&code=good" + gIss); r.Code != http.StatusForbidden || !strings.Contains(r.Body.String(), "спам") || c.cookies[viewerCookieSecure] != nil {
			t.Fatalf("санкция: %d", r.Code)
		}
	})
	t.Run("лимит запросов", func(t *testing.T) {
		c, _, _, _ := oauthClient(t, true, true)
		var last int
		for i := 0; i < oauthBurst+2; i++ {
			last = c.get(cb + "?state=x&code=y").Code
		}
		if last != http.StatusTooManyRequests {
			t.Fatalf("лимит: %d", last)
		}
	})
	t.Run("сообщения только из allowlist", func(t *testing.T) {
		c, _, _, _ := oauthClient(t, true, true)
		if b := c.get("/account/login?oauth=%3Cscript%3E").Body.String(); strings.Contains(b, "<script>") {
			t.Fatal("произвольный текст из URL")
		}
		if b := c.get("/account/login?oauth=state").Body.String(); !strings.Contains(b, "Сеанс входа устарел") {
			t.Fatal("нет сообщения об ошибке state")
		}
	})
}

func TestOAuthLoginAndSignup(t *testing.T) {
	c, fv, fo, _ := oauthClient(t, true, true)
	fv.add("a@example.com", "pw")
	fo.known["g-1"] = "a@example.com"
	st := oauthStart(t, c, "google")
	r := c.get(oauth.CallbackPath(oauth.Google) + "?state=" + st + "&code=good")
	if r.Code != http.StatusSeeOther || loc(r) != "/" || c.cookies[viewerCookieSecure] == nil {
		t.Fatalf("вход: %d %s", r.Code, loc(r))
	}
	if _, ok := c.cookies[oauthBindSecure]; ok {
		t.Fatal("cookie привязки не удалена")
	}
	if b := c.get("/account").Body.String(); !strings.Contains(b, "Google") {
		t.Fatal("раздел привязок не показан")
	}
	// Новый зритель: страница согласия 18+, без галочки — отказ.
	delete(c.cookies, viewerCookieSecure)
	st = oauthStart(t, c, "yandex")
	r = c.get(oauth.CallbackPath(oauth.Yandex) + "?state=" + st + "&code=good")
	if r.Code != http.StatusSeeOther || loc(r) != oauthCompletePath || c.cookies[oauthPendingSecure] == nil {
		t.Fatalf("регистрация: %d %s", r.Code, loc(r))
	}
	g := c.get(oauthCompletePath)
	if g.Code != http.StatusOK || !strings.Contains(g.Body.String(), "new@example.com") {
		t.Fatalf("страница согласия: %d", g.Code)
	}
	tok := csrfFrom(t, g.Body.String())
	if r := c.post(oauthCompletePath, url.Values{"_csrf": {tok}}, nil); r.Code != http.StatusUnprocessableEntity || c.cookies[viewerCookieSecure] != nil {
		t.Fatalf("без 18+: %d", r.Code)
	}
	if r := c.post(oauthCompletePath, url.Values{"adult": {"1"}}, nil); r.Code != http.StatusForbidden {
		t.Fatalf("без CSRF: %d", r.Code)
	}
	if r := c.post(oauthCompletePath, url.Values{"_csrf": {tok}, "adult": {"1"}}, nil); r.Code != http.StatusSeeOther || c.cookies[viewerCookieSecure] == nil {
		t.Fatalf("регистрация: %d %s", r.Code, r.Body.String())
	}
	if r := c.get(oauthCompletePath); r.Code != http.StatusNotFound {
		t.Fatalf("повтор страницы согласия: %d", r.Code)
	}
}
