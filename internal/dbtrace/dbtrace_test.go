package dbtrace

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

func TestSlowQueryLogged(t *testing.T) {
	var buf bytes.Buffer
	now := time.Unix(0, 0)
	s := &Slow{Threshold: 200 * time.Millisecond, Log: slog.New(slog.NewTextHandler(&buf, nil)), Now: func() time.Time { return now }}
	run := func(d time.Duration, err error) string {
		buf.Reset()
		ctx := s.TraceQueryStart(context.Background(), nil, pgx.TraceQueryStartData{SQL: "-- name: ListCatalog :many\nSELECT 1", Args: []any{"секрет"}})
		now = now.Add(d)
		s.TraceQueryEnd(ctx, nil, pgx.TraceQueryEndData{Err: err})
		return buf.String()
	}
	if out := run(50*time.Millisecond, nil); out != "" {
		t.Fatalf("быстрый запрос не логируется: %s", out)
	}
	out := run(350*time.Millisecond, nil)
	if !strings.Contains(out, "slow sql query") || !strings.Contains(out, "query=ListCatalog") || !strings.Contains(out, "duration_ms=350") {
		t.Fatalf("медленный запрос: %s", out)
	}
	if strings.Contains(out, "секрет") {
		t.Fatal("параметры запроса попали в лог")
	}
	if out := run(time.Second, errors.New("canceling statement due to statement timeout")); !strings.Contains(out, "slow sql query failed") {
		t.Fatalf("медленная ошибка: %s", out)
	}
	if out := run(time.Millisecond, errors.New("x")); out != "" {
		t.Fatalf("быстрая ошибка: %s", out)
	}
	if QueryName("SELECT 1") != "unnamed" {
		t.Fatal("unnamed")
	}
}
