package server

import (
	"net/http"
	"time"
)

// TestAgeKey — только для тестов (32 байта). В production не используется:
// ключ берётся из APP_AGE_KEY. New подставляет его, лишь когда AgeKey пуст и идёт go test.
var TestAgeKey = []byte("0123456789abcdef0123456789abcdef")

// Adult добавляет к запросу валидную подписанную cookie подтверждения возраста (для тестов).
func Adult(r *http.Request) *http.Request {
	val, err := signAgeToken(TestAgeKey, time.Now(), time.Now().Add(AgeMaxAge))
	if err != nil {
		panic(err)
	}
	r.AddCookie(&http.Cookie{Name: AgeCookie, Value: val})
	return r
}
