package oauth

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"net/http"
	"net/url"
)

// Яндекс ID: OAuth 2.0 с PKCE S256 (code_challenge), обмен кода на oauth.yandex.ru/token,
// данные — login.yandex.ru/info (заголовок Authorization: OAuth). Проверяется client_id токена.
const (
	YandexAuth  = "https://oauth.yandex.ru/authorize"
	YandexToken = "https://oauth.yandex.ru/token"
	YandexInfo  = "https://login.yandex.ru/info?format=json"
)

// YandexClient — Яндекс ID.
type YandexClient struct {
	ClientID, Secret, Redirect                string
	AuthEndpoint, TokenEndpoint, InfoEndpoint string
	HTTP                                      *http.Client
}

// NewYandex — клиент с адресами Яндекса.
func NewYandex(id, secret, redirect string) *YandexClient {
	return &YandexClient{ClientID: id, Secret: secret, Redirect: redirect, AuthEndpoint: YandexAuth, TokenEndpoint: YandexToken, InfoEndpoint: YandexInfo, HTTP: httpClient()}
}

func (y *YandexClient) Provider() Provider { return Yandex }

// CheckIssuer — Яндекс iss в ответе авторизации не присылает; присланный посторонний — отказ.
func (y *YandexClient) CheckIssuer(iss string) bool { return iss == "" }

func (y *YandexClient) AuthURL(_ context.Context, state, challenge, _ string) (string, error) {
	return buildURL(y.AuthEndpoint, url.Values{
		"response_type": {"code"}, "client_id": {y.ClientID}, "redirect_uri": {y.Redirect},
		"scope": {"login:email"}, "state": {state}, "force_confirm": {"yes"},
		"code_challenge": {challenge}, "code_challenge_method": {"S256"},
	}), nil
}

func (y *YandexClient) Exchange(ctx context.Context, cb Callback) (Identity, error) {
	var tr struct {
		AccessToken string `json:"access_token"`
	}
	if err := postForm(ctx, y.HTTP, y.TokenEndpoint, url.Values{
		"grant_type": {"authorization_code"}, "code": {cb.Code}, "code_verifier": {cb.Verifier},
	}, &tr, y.ClientID, y.Secret); err != nil {
		return Identity{}, err
	}
	if tr.AccessToken == "" {
		return Identity{}, ErrProvider
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, y.InfoEndpoint, nil)
	if err != nil {
		return Identity{}, err
	}
	req.Header.Set("Authorization", "OAuth "+tr.AccessToken)
	var info struct {
		ID           json.Number `json:"id"`
		ClientID     string      `json:"client_id"`
		DefaultEmail string      `json:"default_email"`
	}
	if err := doJSON(y.HTTP, req, &info); err != nil {
		return Identity{}, err
	}
	// Токен выдан нашему приложению (аналог проверки audience).
	if subtle.ConstantTimeCompare([]byte(info.ClientID), []byte(y.ClientID)) != 1 || !validSubject(info.ID.String()) {
		return Identity{}, ErrProvider
	}
	// default_email — адрес аккаунта Яндекса, подтверждённый Яндексом (решение владельца, ADR 0090).
	return Identity{Provider: Yandex, Subject: info.ID.String(), Email: info.DefaultEmail, EmailVerified: info.DefaultEmail != ""}, nil
}
