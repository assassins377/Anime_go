package oauth

import (
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

var testKey, _ = rsa.GenerateKey(rand.Reader, 2048)

func b64(b []byte) string { return base64.RawURLEncoding.EncodeToString(b) }

func signJWT(t *testing.T, header, claims map[string]any, key *rsa.PrivateKey) string {
	t.Helper()
	h, _ := json.Marshal(header)
	c, _ := json.Marshal(claims)
	in := b64(h) + "." + b64(c)
	sum := sha256.Sum256([]byte(in))
	sig, err := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, sum[:])
	if err != nil {
		t.Fatal(err)
	}
	return in + "." + b64(sig)
}

type fakeGoogle struct {
	srv     *httptest.Server
	idToken string
	form    url.Values
	jwksN   int
}

func newFakeGoogle(t *testing.T) *fakeGoogle {
	f := &fakeGoogle{}
	mux := http.NewServeMux()
	f.srv = httptest.NewServer(mux)
	t.Cleanup(f.srv.Close)
	mux.HandleFunc("/.well-known/openid-configuration", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"issuer": "https://accounts.google.com", "authorization_endpoint": f.srv.URL + "/auth",
			"token_endpoint": f.srv.URL + "/token", "jwks_uri": f.srv.URL + "/jwks", "code_challenge_methods_supported": []string{"plain", "S256"}})
	})
	mux.HandleFunc("/jwks", func(w http.ResponseWriter, r *http.Request) {
		f.jwksN++
		_ = json.NewEncoder(w).Encode(map[string]any{"keys": []map[string]string{{"kty": "RSA", "kid": "k1", "alg": "RS256", "use": "sig",
			"n": b64(testKey.N.Bytes()), "e": b64(big.NewInt(int64(testKey.E)).Bytes())}}})
	})
	mux.HandleFunc("/token", func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		f.form = r.PostForm
		_ = json.NewEncoder(w).Encode(map[string]any{"id_token": f.idToken, "access_token": "x"})
	})
	return f
}

func (f *fakeGoogle) client() *GoogleClient {
	g := NewGoogle("cid.apps", "sec", "https://lainlinux.ru/account/oauth/google/callback")
	g.DiscoveryURL = f.srv.URL + "/.well-known/openid-configuration"
	g.HTTP = f.srv.Client()
	return g
}

func goodClaims() map[string]any {
	now := time.Now()
	return map[string]any{"iss": "https://accounts.google.com", "aud": "cid.apps", "azp": "cid.apps", "sub": "1234567890",
		"exp": now.Add(time.Hour).Unix(), "iat": now.Unix(), "nonce": "nonce-value-0123456789abcdef", "email": "a@example.com", "email_verified": true}
}

func TestGoogleIDToken(t *testing.T) {
	f := newFakeGoogle(t)
	hdr := map[string]any{"alg": "RS256", "kid": "k1", "typ": "JWT"}
	cases := []struct {
		name   string
		mod    func(h, c map[string]any)
		key    *rsa.PrivateKey
		nonce  string
		wantOK bool
	}{
		{"ok", func(h, c map[string]any) {}, testKey, "nonce-value-0123456789abcdef", true},
		{"wrong iss", func(h, c map[string]any) { c["iss"] = "https://evil.example" }, testKey, "nonce-value-0123456789abcdef", false},
		{"wrong aud", func(h, c map[string]any) { c["aud"] = "other.apps"; delete(c, "azp") }, testKey, "nonce-value-0123456789abcdef", false},
		{"multi aud wrong azp", func(h, c map[string]any) { c["aud"] = []string{"cid.apps", "x"}; c["azp"] = "x" }, testKey, "nonce-value-0123456789abcdef", false},
		{"nonce mismatch", func(h, c map[string]any) {}, testKey, "other-nonce-0123456789abcdef", false},
		{"empty nonce", func(h, c map[string]any) { c["nonce"] = "" }, testKey, "", false},
		{"expired", func(h, c map[string]any) { c["exp"] = time.Now().Add(-time.Hour).Unix() }, testKey, "nonce-value-0123456789abcdef", false},
		{"future iat", func(h, c map[string]any) { c["iat"] = time.Now().Add(time.Hour).Unix() }, testKey, "nonce-value-0123456789abcdef", false},
		{"alg none", func(h, c map[string]any) { h["alg"] = "none" }, testKey, "nonce-value-0123456789abcdef", false},
		{"alg HS256", func(h, c map[string]any) { h["alg"] = "HS256" }, testKey, "nonce-value-0123456789abcdef", false},
		{"unknown kid", func(h, c map[string]any) { h["kid"] = "k9" }, testKey, "nonce-value-0123456789abcdef", false},
		{"bad signature", func(h, c map[string]any) {}, func() *rsa.PrivateKey { k, _ := rsa.GenerateKey(rand.Reader, 2048); return k }(), "nonce-value-0123456789abcdef", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h, c := map[string]any{}, goodClaims()
			for k, v := range hdr {
				h[k] = v
			}
			tc.mod(h, c)
			f.idToken = signJWT(t, h, c, tc.key)
			id, err := f.client().Exchange(context.Background(), Callback{Code: "code", Verifier: "ver", Nonce: tc.nonce})
			if tc.wantOK {
				if err != nil || id.Subject != "1234567890" || !id.EmailVerified || id.Provider != Google {
					t.Fatalf("ok: %+v %v", id, err)
				}
				if f.form.Get("code_verifier") != "ver" || f.form.Get("grant_type") != "authorization_code" || f.form.Get("redirect_uri") == "" {
					t.Fatalf("обмен без PKCE/redirect_uri: %v", f.form)
				}
				return
			}
			if !errors.Is(err, ErrProvider) {
				t.Fatalf("ожидался отказ, получено %+v %v", id, err)
			}
		})
	}
}

func TestGoogleAuthURLAndIssuer(t *testing.T) {
	f := newFakeGoogle(t)
	g := f.client()
	u, err := g.AuthURL(context.Background(), "st", Challenge("ver"), "nn")
	if err != nil {
		t.Fatal(err)
	}
	pu, _ := url.Parse(u)
	q := pu.Query()
	if q.Get("code_challenge_method") != "S256" || q.Get("code_challenge") != Challenge("ver") || q.Get("state") != "st" || q.Get("nonce") != "nn" || q.Get("scope") != "openid email" {
		t.Fatalf("адрес авторизации: %s", u)
	}
	if !g.CheckIssuer("") || !g.CheckIssuer("https://accounts.google.com") || g.CheckIssuer("https://oauth.yandex.ru") {
		t.Fatal("RFC 9207 iss: mix-up не отклонён")
	}
	if (&YandexClient{}).CheckIssuer("https://accounts.google.com") || (&VKClient{}).CheckIssuer("https://accounts.google.com") {
		t.Fatal("чужой iss у Яндекса/VK должен отклоняться")
	}
}

func TestGoogleDiscoveryIssuerChecked(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"issuer": "https://evil.example", "authorization_endpoint": "https://e/a", "token_endpoint": "https://e/t", "jwks_uri": "https://e/j", "code_challenge_methods_supported": []string{"S256"}})
	}))
	defer srv.Close()
	g := NewGoogle("c", "s", "r")
	g.DiscoveryURL, g.HTTP = srv.URL, srv.Client()
	if _, err := g.AuthURL(context.Background(), "s", "c", "n"); !errors.Is(err, ErrProvider) {
		t.Fatalf("чужой issuer в discovery: %v", err)
	}
}

func TestYandex(t *testing.T) {
	var clientID = "yid"
	var auth string
	mux := http.NewServeMux()
	srv := httptest.NewServer(mux)
	defer srv.Close()
	mux.HandleFunc("/token", func(w http.ResponseWriter, r *http.Request) {
		auth = r.Header.Get("Authorization")
		_ = r.ParseForm()
		if r.PostForm.Get("code_verifier") != "ver" {
			w.WriteHeader(400)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"access_token": "tok"})
	})
	mux.HandleFunc("/info", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "OAuth tok" {
			w.WriteHeader(401)
			return
		}
		_, _ = w.Write([]byte(`{"id":"777","client_id":"` + clientID + `","default_email":"y@yandex.ru"}`))
	})
	y := NewYandex("yid", "ysec", "https://lainlinux.ru/account/oauth/yandex/callback")
	y.TokenEndpoint, y.InfoEndpoint, y.HTTP = srv.URL+"/token", srv.URL+"/info", srv.Client()
	id, err := y.Exchange(context.Background(), Callback{Code: "c", Verifier: "ver"})
	if err != nil || id.Subject != "777" || !id.EmailVerified || !strings.HasPrefix(auth, "Basic ") {
		t.Fatalf("%+v %v %q", id, err, auth)
	}
	clientID = "other-app" // токен выдан другому приложению
	if _, err := y.Exchange(context.Background(), Callback{Code: "c", Verifier: "ver"}); !errors.Is(err, ErrProvider) {
		t.Fatalf("чужой client_id: %v", err)
	}
	u, _ := y.AuthURL(context.Background(), "st", "ch", "")
	if !strings.Contains(u, "code_challenge_method=S256") || !strings.Contains(u, "scope=login%3Aemail") {
		t.Fatal(u)
	}
}

func TestVK(t *testing.T) {
	respState, infoID := "st", "55"
	mux := http.NewServeMux()
	srv := httptest.NewServer(mux)
	defer srv.Close()
	mux.HandleFunc("/token", func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		if r.PostForm.Get("device_id") != "dev1" || r.PostForm.Get("code_verifier") != "ver" || r.PostForm.Get("state") != "st" {
			w.WriteHeader(400)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"access_token": "at", "user_id": 55, "state": respState})
	})
	mux.HandleFunc("/info", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"user":{"user_id":"` + infoID + `","email":"v@example.com"}}`))
	})
	v := NewVK("vkid", "https://lainlinux.ru/account/oauth/vk/callback")
	v.TokenEndpoint, v.InfoEndpoint, v.HTTP = srv.URL+"/token", srv.URL+"/info", srv.Client()
	cb := Callback{Code: "c", State: "st", DeviceID: "dev1", Verifier: "ver"}
	id, err := v.Exchange(context.Background(), cb)
	if err != nil || id.Subject != "55" || id.EmailVerified || id.Email != "v@example.com" {
		t.Fatalf("%+v %v", id, err)
	}
	respState = "other"
	if _, err := v.Exchange(context.Background(), cb); !errors.Is(err, ErrProvider) {
		t.Fatalf("state ответа не сверён: %v", err)
	}
	respState, infoID = "st", "56"
	if _, err := v.Exchange(context.Background(), cb); !errors.Is(err, ErrProvider) {
		t.Fatalf("user_id не сверён: %v", err)
	}
	cb.DeviceID = "bad device"
	if _, err := v.Exchange(context.Background(), cb); !errors.Is(err, ErrProvider) {
		t.Fatalf("device_id: %v", err)
	}
}

func TestFromEnv(t *testing.T) {
	env := map[string]string{}
	get := func(k string) string { return env[k] }
	s, err := FromEnv(get, "https://lainlinux.ru")
	if err != nil || len(s) != 0 {
		t.Fatalf("без ключей провайдеров нет: %v %v", s, err)
	}
	env["APP_OAUTH_VK_CLIENT_ID"] = "123"
	s, err = FromEnv(get, "https://lainlinux.ru/")
	if err != nil || len(s) != 1 || s[VK] == nil || s[VK].(*VKClient).Redirect != "https://lainlinux.ru/account/oauth/vk/callback" {
		t.Fatalf("VK только по ID: %v %v", s, err)
	}
	env["APP_OAUTH_GOOGLE_CLIENT_ID"] = "g.apps"
	if _, err := FromEnv(get, "https://lainlinux.ru"); !errors.Is(err, ErrConfig) {
		t.Fatalf("Google без секрета — ошибка: %v", err)
	}
	env["APP_OAUTH_GOOGLE_CLIENT_SECRET"] = "s"
	env["APP_OAUTH_YANDEX_CLIENT_SECRET"] = "s"
	if _, err := FromEnv(get, "https://lainlinux.ru"); !errors.Is(err, ErrConfig) {
		t.Fatalf("Яндекс без id — ошибка: %v", err)
	}
	env["APP_OAUTH_YANDEX_CLIENT_ID"] = "y"
	s, err = FromEnv(get, "https://lainlinux.ru")
	if err != nil || len(s.Enabled()) != 3 || s.Enabled()[0] != Google {
		t.Fatalf("%v %v", s.Enabled(), err)
	}
}

func TestChallengeRFC7636(t *testing.T) {
	if Challenge("dBjftJeZ4CVP-mB92K27uhbUJU1p1r_wW1gFWFOEjXk") != "E9Melhoa2OwvFrEMTJguCHaoeK1t8URWbuGJSstw-cM" {
		t.Fatal("S256 не по RFC 7636")
	}
	r, _ := Random()
	if len(r) != 43 {
		t.Fatal(len(r))
	}
}
