package oauth

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"net/http"
	"net/url"
	"regexp"
	"strings"
)

// VK ID: OAuth 2.1, PKCE S256 обязателен, публичный клиент (без секрета). Возврат: code, state,
// device_id; обмен — id.vk.ru/oauth2/auth (state повторяется и сверяется в ответе), данные —
// id.vk.ru/oauth2/user_info; user_id ответа токена и данных обязан совпасть.
const (
	VKAuth  = "https://id.vk.ru/authorize"
	VKToken = "https://id.vk.ru/oauth2/auth"
	VKInfo  = "https://id.vk.ru/oauth2/user_info"
)

// VKClient — VK ID.
type VKClient struct {
	ClientID, Redirect                        string
	AuthEndpoint, TokenEndpoint, InfoEndpoint string
	HTTP                                      *http.Client
}

// NewVK — клиент с адресами VK ID.
func NewVK(id, redirect string) *VKClient {
	return &VKClient{ClientID: id, Redirect: redirect, AuthEndpoint: VKAuth, TokenEndpoint: VKToken, InfoEndpoint: VKInfo, HTTP: httpClient()}
}

func (v *VKClient) Provider() Provider { return VK }

func (v *VKClient) CheckIssuer(iss string) bool { return iss == "" }

var deviceRe = regexp.MustCompile(`^[A-Za-z0-9._\-]{1,512}$`)

func (v *VKClient) AuthURL(_ context.Context, state, challenge, _ string) (string, error) {
	return buildURL(v.AuthEndpoint, url.Values{
		"response_type": {"code"}, "client_id": {v.ClientID}, "redirect_uri": {v.Redirect},
		"scope": {"email"}, "state": {state},
		"code_challenge": {challenge}, "code_challenge_method": {"S256"},
	}), nil
}

func vkID(raw json.RawMessage) string {
	return strings.Trim(strings.TrimSpace(string(raw)), `"`)
}

func (v *VKClient) Exchange(ctx context.Context, cb Callback) (Identity, error) {
	if !deviceRe.MatchString(cb.DeviceID) {
		return Identity{}, ErrProvider
	}
	var tr struct {
		AccessToken string          `json:"access_token"`
		UserID      json.RawMessage `json:"user_id"`
		State       string          `json:"state"`
	}
	if err := postForm(ctx, v.HTTP, v.TokenEndpoint, url.Values{
		"grant_type": {"authorization_code"}, "code": {cb.Code}, "code_verifier": {cb.Verifier},
		"redirect_uri": {v.Redirect}, "client_id": {v.ClientID}, "device_id": {cb.DeviceID}, "state": {cb.State},
	}, &tr, "", ""); err != nil {
		return Identity{}, err
	}
	if tr.AccessToken == "" || subtle.ConstantTimeCompare([]byte(tr.State), []byte(cb.State)) != 1 {
		return Identity{}, ErrProvider
	}
	var info struct {
		User struct {
			UserID json.RawMessage `json:"user_id"`
			Email  string          `json:"email"`
		} `json:"user"`
	}
	if err := postForm(ctx, v.HTTP, v.InfoEndpoint, url.Values{"client_id": {v.ClientID}, "access_token": {tr.AccessToken}}, &info, "", ""); err != nil {
		return Identity{}, err
	}
	sub := vkID(info.User.UserID)
	if !validSubject(sub) || sub != vkID(tr.UserID) {
		return Identity{}, ErrProvider
	}
	// VK ID не сообщает, подтверждён ли адрес: считаем неподтверждённым (ADR 0090).
	return Identity{Provider: VK, Subject: sub, Email: info.User.Email}, nil
}
