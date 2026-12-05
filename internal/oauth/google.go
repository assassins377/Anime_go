package oauth

import (
	"context"
	"crypto"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"math/big"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

// GoogleDiscovery — документ OpenID Connect Discovery Google.
const GoogleDiscovery = "https://accounts.google.com/.well-known/openid-configuration"

// googleIssuers — допустимые iss в id_token (документация Google OpenID Connect).
var googleIssuers = []string{"https://accounts.google.com", "accounts.google.com"}

// GoogleClient — OpenID Connect: discovery, JWKS, проверка id_token.
type GoogleClient struct {
	ClientID, Secret, Redirect string
	// DiscoveryURL — адрес discovery (тесты подменяют); Issuers — допустимые iss.
	DiscoveryURL string
	Issuers      []string
	HTTP         *http.Client
	Now          func() time.Time

	mu        sync.Mutex
	disc      discovery
	discAt    time.Time
	keys      map[string]*rsa.PublicKey
	keysAt    time.Time
	lastFetch time.Time
}

type discovery struct {
	Issuer  string   `json:"issuer"`
	Auth    string   `json:"authorization_endpoint"`
	Token   string   `json:"token_endpoint"`
	JWKS    string   `json:"jwks_uri"`
	Methods []string `json:"code_challenge_methods_supported"`
}

// NewGoogle — клиент Google с настоящим discovery.
func NewGoogle(id, secret, redirect string) *GoogleClient {
	return &GoogleClient{ClientID: id, Secret: secret, Redirect: redirect, DiscoveryURL: GoogleDiscovery, Issuers: googleIssuers, HTTP: httpClient()}
}

func (g *GoogleClient) Provider() Provider { return Google }

func (g *GoogleClient) now() time.Time {
	if g.Now != nil {
		return g.Now()
	}
	return time.Now()
}

func (g *GoogleClient) issuerOK(iss string) bool {
	for _, x := range g.Issuers {
		if subtle.ConstantTimeCompare([]byte(x), []byte(iss)) == 1 {
			return true
		}
	}
	return false
}

// CheckIssuer — RFC 9207: присланный iss обязан совпасть с Google.
func (g *GoogleClient) CheckIssuer(iss string) bool { return iss == "" || g.issuerOK(iss) }

func httpsURL(s string) bool {
	u, err := url.Parse(s)
	return err == nil && u.Host != "" && (u.Scheme == "https" || (u.Scheme == "http" && strings.HasPrefix(u.Host, "127.0.0.1")))
}

func (g *GoogleClient) discover(ctx context.Context) (discovery, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.disc.Token != "" && g.now().Sub(g.discAt) < 24*time.Hour {
		return g.disc, nil
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, g.DiscoveryURL, nil)
	if err != nil {
		return discovery{}, err
	}
	var d discovery
	if err := doJSON(g.HTTP, req, &d); err != nil {
		return discovery{}, err
	}
	if !g.issuerOK(d.Issuer) || !httpsURL(d.Auth) || !httpsURL(d.Token) || !httpsURL(d.JWKS) {
		return discovery{}, ErrProvider
	}
	s256 := false
	for _, m := range d.Methods {
		s256 = s256 || m == "S256"
	}
	if !s256 {
		return discovery{}, ErrProvider
	}
	g.disc, g.discAt = d, g.now()
	return d, nil
}

func (g *GoogleClient) AuthURL(ctx context.Context, state, challenge, nonce string) (string, error) {
	d, err := g.discover(ctx)
	if err != nil {
		return "", err
	}
	return buildURL(d.Auth, url.Values{
		"response_type": {"code"}, "client_id": {g.ClientID}, "redirect_uri": {g.Redirect},
		"scope": {"openid email"}, "state": {state}, "nonce": {nonce},
		"code_challenge": {challenge}, "code_challenge_method": {"S256"}, "prompt": {"select_account"},
	}), nil
}

func (g *GoogleClient) Exchange(ctx context.Context, cb Callback) (Identity, error) {
	d, err := g.discover(ctx)
	if err != nil {
		return Identity{}, err
	}
	var tr struct {
		IDToken string `json:"id_token"`
	}
	err = postForm(ctx, g.HTTP, d.Token, url.Values{
		"grant_type": {"authorization_code"}, "code": {cb.Code}, "redirect_uri": {g.Redirect},
		"client_id": {g.ClientID}, "client_secret": {g.Secret}, "code_verifier": {cb.Verifier},
	}, &tr, "", "")
	if err != nil {
		return Identity{}, err
	}
	return g.VerifyIDToken(ctx, tr.IDToken, cb.Nonce)
}

// GoogleClaims — проверяемые поля id_token.
type GoogleClaims struct {
	Iss           string          `json:"iss"`
	Sub           string          `json:"sub"`
	Aud           json.RawMessage `json:"aud"`
	Azp           string          `json:"azp"`
	Exp           int64           `json:"exp"`
	Iat           int64           `json:"iat"`
	Nonce         string          `json:"nonce"`
	Email         string          `json:"email"`
	EmailVerified json.RawMessage `json:"email_verified"`
}

const skew = 2 * time.Minute

// VerifyIDToken — подпись RS256 по JWKS, iss, aud (и azp), exp, iat, nonce, sub.
func (g *GoogleClient) VerifyIDToken(ctx context.Context, tok, nonce string) (Identity, error) {
	parts := strings.Split(tok, ".")
	if len(parts) != 3 || len(tok) > 16<<10 {
		return Identity{}, ErrProvider
	}
	hb, err1 := base64.RawURLEncoding.DecodeString(parts[0])
	pb, err2 := base64.RawURLEncoding.DecodeString(parts[1])
	sig, err3 := base64.RawURLEncoding.DecodeString(parts[2])
	if err1 != nil || err2 != nil || err3 != nil {
		return Identity{}, ErrProvider
	}
	var h struct {
		Alg string `json:"alg"`
		Kid string `json:"kid"`
	}
	if json.Unmarshal(hb, &h) != nil || h.Alg != "RS256" || h.Kid == "" {
		return Identity{}, ErrProvider
	}
	key, err := g.key(ctx, h.Kid)
	if err != nil {
		return Identity{}, err
	}
	sum := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	if rsa.VerifyPKCS1v15(key, crypto.SHA256, sum[:], sig) != nil {
		return Identity{}, ErrProvider
	}
	var c GoogleClaims
	if json.Unmarshal(pb, &c) != nil {
		return Identity{}, ErrProvider
	}
	if !g.issuerOK(c.Iss) || !audOK(c.Aud, c.Azp, g.ClientID) {
		return Identity{}, ErrProvider
	}
	now := g.now()
	if c.Exp == 0 || now.After(time.Unix(c.Exp, 0).Add(skew)) || time.Unix(c.Iat, 0).After(now.Add(skew)) {
		return Identity{}, ErrProvider
	}
	if nonce == "" || subtle.ConstantTimeCompare([]byte(c.Nonce), []byte(nonce)) != 1 {
		return Identity{}, ErrProvider
	}
	if !validSubject(c.Sub) {
		return Identity{}, ErrProvider
	}
	ev := strings.Trim(string(c.EmailVerified), `"`) == "true"
	return Identity{Provider: Google, Subject: c.Sub, Email: c.Email, EmailVerified: ev && c.Email != ""}, nil
}

// audOK — aud строкой или массивом содержит наш client_id; при нескольких aud и при наличии azp — azp наш.
func audOK(raw json.RawMessage, azp, id string) bool {
	var one string
	var many []string
	if json.Unmarshal(raw, &one) == nil {
		many = []string{one}
	} else if json.Unmarshal(raw, &many) != nil {
		return false
	}
	found := false
	for _, a := range many {
		found = found || a == id
	}
	if !found {
		return false
	}
	if len(many) > 1 || azp != "" {
		return azp == id
	}
	return true
}

func (g *GoogleClient) key(ctx context.Context, kid string) (*rsa.PublicKey, error) {
	g.mu.Lock()
	k, ok := g.keys[kid]
	fresh := g.now().Sub(g.keysAt) < 6*time.Hour
	recent := g.now().Sub(g.lastFetch) < time.Minute
	g.mu.Unlock()
	if ok && fresh {
		return k, nil
	}
	if recent && ok {
		return k, nil
	}
	if recent {
		return nil, ErrProvider // неизвестный kid: не чаще одного обновления JWKS в минуту
	}
	d, err := g.discover(ctx)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, d.JWKS, nil)
	if err != nil {
		return nil, err
	}
	var set struct {
		Keys []struct {
			Kty, Kid, Alg, Use, N, E string
		} `json:"keys"`
	}
	g.mu.Lock()
	g.lastFetch = g.now()
	g.mu.Unlock()
	if err := doJSON(g.HTTP, req, &set); err != nil {
		return nil, err
	}
	keys := map[string]*rsa.PublicKey{}
	for _, j := range set.Keys {
		if j.Kty != "RSA" || (j.Alg != "" && j.Alg != "RS256") || (j.Use != "" && j.Use != "sig") {
			continue
		}
		nb, err1 := base64.RawURLEncoding.DecodeString(j.N)
		eb, err2 := base64.RawURLEncoding.DecodeString(j.E)
		if err1 != nil || err2 != nil || len(nb) < 256 || len(eb) == 0 || len(eb) > 4 {
			continue
		}
		e := int(new(big.Int).SetBytes(eb).Int64())
		if e < 3 {
			continue
		}
		keys[j.Kid] = &rsa.PublicKey{N: new(big.Int).SetBytes(nb), E: e}
	}
	g.mu.Lock()
	g.keys, g.keysAt = keys, g.now()
	g.mu.Unlock()
	if k, ok := keys[kid]; ok {
		return k, nil
	}
	return nil, ErrProvider
}
