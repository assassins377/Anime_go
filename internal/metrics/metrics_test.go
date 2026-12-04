package metrics

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/labstack/echo/v5"
)

func scrape(t *testing.T, r *Registry) string {
	t.Helper()
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("scrape %d", rec.Code)
	}
	return rec.Body.String()
}

func TestNormalizedLabels(t *testing.T) {
	e := echo.New()
	e.GET("/anime/:slug", func(c *echo.Context) error { return c.NoContent(200) })
	r := New()
	r.SetRoutes(e)
	r.Observe("/anime/:slug", http.MethodGet, 200, 3*time.Millisecond)
	r.Observe("/anime/secret-title", http.MethodGet, 404, time.Millisecond) // фактический путь — не метка
	r.Observe("", "PROPFIND", 405, time.Millisecond)
	r.Observe("/static*", http.MethodGet, 200, time.Millisecond)
	r.Observe("/anime/:slug", http.MethodGet, 0, time.Millisecond) // некорректный статус → 5xx
	out := scrape(t, r)
	for _, want := range []string{
		`goanime_http_requests_total{route="/anime/:slug",method="GET",code="2xx"} 1`,
		`goanime_http_requests_total{route="other",method="GET",code="4xx"} 1`,
		`goanime_http_requests_total{route="other",method="other",code="4xx"} 1`,
		`goanime_http_requests_total{route="/static/*",method="GET",code="2xx"} 1`,
		`goanime_http_requests_total{route="/anime/:slug",method="GET",code="5xx"} 1`,
		`goanime_http_request_duration_seconds_bucket{route="/anime/:slug",le="0.005"} 2`,
		`goanime_http_request_duration_seconds_bucket{route="/anime/:slug",le="+Inf"} 2`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("нет %s в\n%s", want, out)
		}
	}
	if strings.Contains(out, "secret-title") || strings.Contains(out, "PROPFIND") {
		t.Fatal("фактический путь или метод попал в метки")
	}
}

func TestCardinalityBounded(t *testing.T) {
	r := New()
	r.SetRoutes(echo.New())
	for i := range 5000 {
		r.Observe("/x"+strings.Repeat("a", i%50), "M"+string(rune('A'+i%26)), 200+i%400, time.Millisecond)
	}
	r.mu.Lock()
	n, l := len(r.reqs), len(r.lat)
	r.mu.Unlock()
	if n > 8 || l != 1 { // other × {other} × {2xx..5xx}
		t.Fatalf("серии растут: %d %d", n, l)
	}
}

func TestHandlerRestrictions(t *testing.T) {
	r := New()
	for _, c := range []struct {
		m, p string
		code int
	}{{"POST", "/metrics", 405}, {"GET", "/debug/pprof/", 404}, {"GET", "/", 404}, {"GET", "/metrics/x", 404}, {"HEAD", "/metrics", 200}} {
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, httptest.NewRequest(c.m, c.p, nil))
		if rec.Code != c.code {
			t.Errorf("%s %s: %d, want %d", c.m, c.p, rec.Code, c.code)
		}
		if rec.Header().Get("Cache-Control") != "no-store" || !strings.Contains(rec.Header().Get("X-Robots-Tag"), "noindex") {
			t.Errorf("%s %s: заголовки кэша/индексации", c.m, c.p)
		}
	}
}

func TestSourcesAndFailures(t *testing.T) {
	r := New()
	r.Ready = func(context.Context) bool { return false }
	r.Pool = func() PoolStat { return PoolStat{Total: 3, Idle: 1, Acquired: 2, Max: 4, EmptyAcquire: 7} }
	r.Queue = func(context.Context) (QueueStat, error) {
		return QueueStat{}, errors.New("dial tcp 10.0.0.1: password=hunter2")
	}
	r.Notify = func(context.Context) (NotifyStat, error) {
		return NotifyStat{}, errors.New("dial tcp 10.0.0.1: password=hunter2")
	}
	r.PendingOld = func(context.Context) (int64, error) {
		return 0, errors.New("dial tcp 10.0.0.1: password=hunter2")
	}
	r.Disks = map[string]string{"hls": t.TempDir(), "gone": "/nonexistent/dir"}
	out := scrape(t, r)
	for _, want := range []string{"goanime_ready 0", "goanime_db_pool_max_connections 4", "goanime_db_pool_empty_acquire_total 7",
		"goanime_media_queue_stats_up 0", "goanime_episode_notify_stats_up 0", "goanime_avatar_pending_old_up 0", `goanime_disk_free_ratio{dir="hls"}`} {
		if !strings.Contains(out, want) {
			t.Errorf("нет %q", want)
		}
	}
	if strings.Contains(out, "hunter2") || strings.Contains(out, "10.0.0.1") || strings.Contains(out, "gone") || strings.Contains(out, "goanime_media_jobs_queued") || strings.Contains(out, "goanime_episode_notify_queued") || strings.Contains(out, "goanime_avatar_pending_old ") {
		t.Fatal("детали ошибки или пустые значения в выводе")
	}
	r.Queue = func(context.Context) (QueueStat, error) { return QueueStat{Queued: 2, OldestReadySeconds: 61.5}, nil }
	r.Notify = func(context.Context) (NotifyStat, error) { return NotifyStat{Queued: 3, OldestReadySeconds: 12}, nil }
	r.PendingOld = func(context.Context) (int64, error) { return 4, nil }
	out = scrape(t, r)
	if !strings.Contains(out, "goanime_media_jobs_queued 2") || !strings.Contains(out, "goanime_media_queue_oldest_ready_seconds 61.5") || !strings.Contains(out, "goanime_media_queue_stats_up 1") {
		t.Fatal(out)
	}
	if !strings.Contains(out, "goanime_episode_notify_queued 3") || !strings.Contains(out, "goanime_episode_notify_oldest_ready_seconds 12") || !strings.Contains(out, "goanime_episode_notify_stats_up 1") {
		t.Fatal(out)
	}
	if !strings.Contains(out, "goanime_avatar_pending_old 4") || !strings.Contains(out, "goanime_avatar_pending_old_up 1") {
		t.Fatal(out)
	}
}

func TestScrapeTimeoutBounded(t *testing.T) {
	r := New()
	r.Queue = func(ctx context.Context) (QueueStat, error) { <-ctx.Done(); return QueueStat{}, ctx.Err() }
	start := time.Now()
	scrape(t, r)
	if d := time.Since(start); d > 3*time.Second {
		t.Fatalf("scrape не ограничен: %v", d)
	}
}

// TestRetentionMetrics — ADR 0085: последний запуск очистки по срокам; ошибка источника — только _up 0.
func TestRetentionMetrics(t *testing.T) {
	r := New()
	r.Retention = func(context.Context) (RetentionStat, error) {
		return RetentionStat{}, errors.New("dial tcp 10.0.0.1: password=hunter2")
	}
	out := scrape(t, r)
	if !strings.Contains(out, "goanime_retention_stats_up 0") || strings.Contains(out, "hunter2") || strings.Contains(out, "goanime_retention_last_run") {
		t.Fatal(out)
	}
	r.Retention = func(context.Context) (RetentionStat, error) {
		return RetentionStat{LastRun: time.Unix(1700000000, 0), Kinds: []string{"episode_comments", "feedback_spam"}, Deleted: []int64{3, 0}, WarningsFailed: 2}, nil
	}
	out = scrape(t, r)
	for _, want := range []string{"goanime_retention_stats_up 1", "goanime_retention_last_run_timestamp_seconds 1.7e+09",
		`goanime_retention_last_deleted{kind="episode_comments"} 3`, `goanime_retention_last_deleted{kind="feedback_spam"} 0`,
		"goanime_retention_inactive_warnings_failed 2"} {
		if !strings.Contains(out, want) {
			t.Errorf("нет %q\n%s", want, out)
		}
	}
	r.Retention = func(context.Context) (RetentionStat, error) { return RetentionStat{Kinds: []string{"a"}}, nil }
	if out = scrape(t, r); !strings.Contains(out, "goanime_retention_stats_up 0") {
		t.Fatal("несовпадение Kinds/Deleted должно давать _up 0")
	}
}
