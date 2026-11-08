package server

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"goanime/internal/metrics"
)

type slowDB struct{}

func (slowDB) Ping(ctx context.Context) error { <-ctx.Done(); return ctx.Err() }

// Метки — шаблоны маршрутов; запрос, путь, IP, cookie и XFF в вывод не попадают; /metrics на публичном сервере нет.
func TestMetricsMiddlewareNoLeak(t *testing.T) {
	reg := metrics.New()
	h := New(Deps{DB: fakeDB{}, Metrics: reg})
	for _, p := range []string{"/anime/very-secret-slug?token=tok123&email=a@b.c", "/wp-login.php?u=x", "/livez", "/metrics", "/debug/pprof/", "/static/app.css?v=1"} {
		r := Adult(httptest.NewRequest(http.MethodGet, p, nil))
		r.Header.Set("X-Forwarded-For", "203.0.113.77")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, r)
		if (p == "/metrics" || p == "/debug/pprof/") && rec.Code != http.StatusNotFound {
			t.Fatalf("%s на публичном сервере: %d", p, rec.Code)
		}
	}
	h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/catalog", nil)) // без cookie → 303 ageGate
	var buf bytes.Buffer
	reg.Write(context.Background(), &buf)
	out := buf.String()
	for _, bad := range []string{"very-secret", "tok123", "a@b.c", "203.0.113", "wp-login", "pprof", "/metrics\""} {
		if strings.Contains(out, bad) {
			t.Fatalf("утечка %q:\n%s", bad, out)
		}
	}
	for _, want := range []string{`route="/anime/:slug",method="GET",code="4xx"`, `route="/livez",method="GET",code="2xx"`, `route="other",method="GET",code="4xx"`, `route="/catalog",method="GET",code="3xx"`} {
		if !strings.Contains(out, want) {
			t.Errorf("нет %s в\n%s", want, out)
		}
	}
}

func TestProbesHeadersAndBoundedReadiness(t *testing.T) {
	for _, p := range []string{"/livez", "/readyz"} {
		rec := do(t, fakeDB{}, p)
		if rec.Header().Get("Cache-Control") != "no-store" || rec.Header().Get("X-Robots-Tag") != "noindex" {
			t.Fatalf("%s: заголовки %v", p, rec.Header())
		}
	}
	// Liveness не зависит от БД.
	if rec := do(t, slowDB{}, "/livez"); rec.Code != http.StatusOK {
		t.Fatalf("livez при недоступной БД: %d", rec.Code)
	}
	start := time.Now()
	rec := do(t, slowDB{}, "/readyz")
	if rec.Code != http.StatusServiceUnavailable || time.Since(start) > 3*time.Second {
		t.Fatalf("readyz: %d за %v", rec.Code, time.Since(start))
	}
	if b := rec.Body.String(); b != "db unavailable" {
		t.Fatalf("тело с деталями: %q", b)
	}
}
