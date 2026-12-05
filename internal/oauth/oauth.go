// Package oauth — вход зрителей через Google (OpenID Connect), Яндекс ID и VK ID (ADR 0090).
//
// Только серверный обмен кода: authorization code + PKCE S256, state и nonce создаёт и хранит
// приложение (internal/viewer). Здесь — построение адреса авторизации, обмен кода и проверка
// ответа провайдера: для Google — подпись id_token по JWKS (RS256), iss, aud/azp, exp, iat, nonce;
// для Яндекса — client_id токена; для VK ID — state и user_id ответа. Секреты не логируются.
package oauth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
)

// Provider — идентификатор провайдера (часть пути /account/oauth/{provider}/…).
type Provider string

const (
	Google Provider = "google"
	Yandex Provider = "yandex"
	VK     Provider = "vk"
)

// All — порядок кнопок.
var All = []Provider{Google, Yandex, VK}

// Label — название на кнопке (одинаково для RU и EN).
func (p Provider) Label() string {
	switch p {
	case Google:
		return "Google"
	case Yandex:
		return "Яндекс ID"
	case VK:
		return "VK ID"
	}
	return string(p)
}

// Valid — известный провайдер.
func Valid(p string) bool {
	for _, x := range All {
		if string(x) == p {
			return true
		}
	}
	return false
}

var (
	// ErrProvider — ответ провайдера не прошёл проверку (подпись, iss, aud, nonce, срок, формат).
	ErrProvider = errors.New("oauth: ответ провайдера не прошёл проверку")
	// ErrUnavailable — провайдер недоступен или вернул ошибку.
	ErrUnavailable = errors.New("oauth: провайдер недоступен")
	// ErrConfig — неполная настройка провайдера в окружении.
	ErrConfig = errors.New("oauth: неполная настройка провайдера")
)

// Identity — проверенный внешний аккаунт.
type Identity struct {
	Provider      Provider
	Subject       string // стабильный идентификатор у провайдера
	Email         string // как вернул провайдер (может быть пустым)
	EmailVerified bool   // провайдер подтвердил владение адресом
}

// Callback — параметры возврата от провайдера и сохранённые значения state.
type Callback struct {
	Code     string
	State    string // как пришёл в URL (для VK — повторяется в обмене и сверяется в ответе)
	DeviceID string // VK ID
	Iss      string // RFC 9207, если провайдер его прислал
	Verifier string // PKCE code_verifier
	Nonce    string
}

// Client — один провайдер.
type Client interface {
	Provider() Provider
	// AuthURL — адрес авторизации (PKCE S256, state, nonce).
	AuthURL(ctx context.Context, state, challenge, nonce string) (string, error)
	// Exchange — обмен кода на сервере и проверка ответа.
	Exchange(ctx context.Context, cb Callback) (Identity, error)
	// CheckIssuer — параметр iss из ответа авторизации (RFC 9207; защита от mix-up), если есть.
	CheckIssuer(iss string) bool
}

// Set — включённые провайдеры (только с ключами).
type Set map[Provider]Client

// Enabled — включённые провайдеры в порядке All.
func (s Set) Enabled() []Provider {
	var out []Provider
	for _, p := range All {
		if _, ok := s[p]; ok {
			out = append(out, p)
		}
	}
	return out
}

// CallbackPath — путь возврата провайдера (redirect URI = APP_BASE_URL + путь).
func CallbackPath(p Provider) string { return "/account/oauth/" + string(p) + "/callback" }

// Env — имена переменных окружения.
var Env = map[Provider][2]string{
	Google: {"APP_OAUTH_GOOGLE_CLIENT_ID", "APP_OAUTH_GOOGLE_CLIENT_SECRET"},
	Yandex: {"APP_OAUTH_YANDEX_CLIENT_ID", "APP_OAUTH_YANDEX_CLIENT_SECRET"},
	VK:     {"APP_OAUTH_VK_CLIENT_ID", ""}, // VK ID: публичный клиент с PKCE, секрет не нужен
}

var idRe = regexp.MustCompile(`^[A-Za-z0-9._\-]{1,200}$`)

// FromEnv — провайдеры, у которых заданы ключи. Без ключей провайдер выключен (нет кнопки и маршрутов).
// Частично заданный провайдер (секрет без id и наоборот) — ошибка конфигурации.
func FromEnv(getenv func(string) string, baseURL string) (Set, error) {
	set := Set{}
	base := strings.TrimRight(baseURL, "/")
	for _, p := range All {
		names := Env[p]
		id := strings.TrimSpace(getenv(names[0]))
		sec := ""
		if names[1] != "" {
			sec = strings.TrimSpace(getenv(names[1]))
		}
		if id == "" && sec == "" {
			continue
		}
		if !idRe.MatchString(id) || (names[1] != "" && (sec == "" || len(sec) > 512)) {
			return nil, fmt.Errorf("%w: %s", ErrConfig, p)
		}
		redirect := base + CallbackPath(p)
		switch p {
		case Google:
			set[p] = NewGoogle(id, sec, redirect)
		case Yandex:
			set[p] = NewYandex(id, sec, redirect)
		case VK:
			set[p] = NewVK(id, redirect)
		}
	}
	return set, nil
}

// --- PKCE и случайные значения ---

// Random — 32 случайных байта в base64url (43 символа: подходит для state, verifier и nonce).
func Random() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

// Challenge — code_challenge для S256 (RFC 7636).
func Challenge(verifier string) string {
	h := sha256.Sum256([]byte(verifier))
	return base64.RawURLEncoding.EncodeToString(h[:])
}

// --- HTTP ---

const maxBody = 1 << 20

func httpClient() *http.Client {
	return &http.Client{Timeout: 10 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}}
}

// doJSON — запрос и разбор JSON; тело ошибки не возвращается (может содержать токены).
func doJSON(c *http.Client, req *http.Request, out any) error {
	req.Header.Set("Accept", "application/json")
	resp, err := c.Do(req)
	if err != nil {
		return ErrUnavailable
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(io.LimitReader(resp.Body, maxBody))
	if err != nil {
		return ErrUnavailable
	}
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("%w: HTTP %d", ErrUnavailable, resp.StatusCode)
	}
	if err := json.Unmarshal(b, out); err != nil {
		return ErrProvider
	}
	return nil
}

func postForm(ctx context.Context, c *http.Client, endpoint string, v url.Values, out any, basicUser, basicPass string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(v.Encode()))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if basicUser != "" {
		req.SetBasicAuth(url.QueryEscape(basicUser), url.QueryEscape(basicPass))
	}
	return doJSON(c, req, out)
}

func buildURL(base string, v url.Values) string {
	return base + "?" + v.Encode() // Encode сортирует ключи
}

var subjectRe = regexp.MustCompile(`^[A-Za-z0-9._\-]{1,255}$`)

func validSubject(s string) bool { return subjectRe.MatchString(s) }
