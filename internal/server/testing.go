package server

import "net/http"

// Adult добавляет к запросу cookie подтверждения возраста (для тестов и проверок).
func Adult(r *http.Request) *http.Request {
	r.AddCookie(&http.Cookie{Name: AgeCookie, Value: ageCookieVal})
	return r
}
