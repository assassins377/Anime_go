package server

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"goanime/internal/catalog"
	"goanime/internal/ratelimit"
	"goanime/web/view"
)

func TestListRateLimit429(t *testing.T) {
	now := time.Unix(0, 0)
	d := Deps{Catalog: fakeCatalog{total: 1}, TrustLoopbackProxy: true,
		ListLimiter: ratelimit.New(1, 2, 100, func() time.Time { return now })}
	h := New(d)
	do := func(path, remote, xff string) *httptest.ResponseRecorder {
		r := Adult(httptest.NewRequest(http.MethodGet, path, nil))
		r.RemoteAddr = remote
		if xff != "" {
			r.Header.Set("X-Forwarded-For", xff)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, r)
		return rec
	}
	// Лимит общий для всех списочных маршрутов одного клиента (за Caddy).
	if c := do("/catalog", "127.0.0.1:1", "198.51.100.1").Code; c != 200 {
		t.Fatal(c)
	}
	if c := do("/search?q=abc", "127.0.0.1:2", "198.51.100.1").Code; c != 200 {
		t.Fatal(c)
	}
	rec := do("/years/2020", "127.0.0.1:3", "198.51.100.1")
	if rec.Code != http.StatusTooManyRequests || rec.Header().Get("Retry-After") != "1" ||
		!strings.Contains(rec.Body.String(), "Слишком много запросов") {
		t.Fatalf("ожидался 429 с Retry-After: %d %q", rec.Code, rec.Header().Get("Retry-After"))
	}
	// Другой клиент за тем же Caddy не страдает; подделанный XFF не даёт обойти лимит.
	if c := do("/catalog", "127.0.0.1:4", "198.51.100.2").Code; c != 200 {
		t.Fatal("другой IP", c)
	}
	if c := do("/catalog", "127.0.0.1:5", "10.9.9.9, 198.51.100.1").Code; c != 429 {
		t.Fatal("подделка начала XFF обошла лимит", c)
	}
	// Остальные страницы лимитом не затронуты.
	if c := do("/help", "127.0.0.1:6", "198.51.100.1").Code; c != 200 {
		t.Fatal("/help", c)
	}
	now = now.Add(time.Second)
	if c := do("/catalog", "127.0.0.1:7", "198.51.100.1").Code; c != 200 {
		t.Fatal("после восстановления токена", c)
	}
}

type slowCatalog struct{}

func (slowCatalog) List(ctx context.Context, _ catalog.Query) (view.Listing, error) {
	<-ctx.Done()
	return view.Listing{}, ctx.Err()
}

func TestListQueryTimeout503(t *testing.T) {
	start := time.Now()
	rec := req(t, Deps{Catalog: slowCatalog{}, QueryTimeout: 50 * time.Millisecond}, http.MethodGet, "/catalog")
	if el := time.Since(start); el > 2*time.Second {
		t.Fatalf("таймаут не сработал: %v", el)
	}
	if rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Retry-After") != RetryAfterSeconds {
		t.Fatalf("истёкший запрос к БД → 503 с Retry-After: %d", rec.Code)
	}
}
