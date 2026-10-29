// Package dbtrace логирует медленные SQL-запросы (pgx QueryTracer). Параметры запросов не логируются.
package dbtrace

import (
	"context"
	"log/slog"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

type startKey struct{}

type start struct {
	at   time.Time
	name string
}

// Slow пишет в лог запросы дольше Threshold (Warn) и ошибки отмены по таймауту.
type Slow struct {
	Threshold time.Duration
	Log       *slog.Logger // nil — slog.Default()
	Now       func() time.Time
}

func (s *Slow) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

// TraceQueryStart запоминает время и имя запроса sqlc («-- name: X» в первой строке).
func (s *Slow) TraceQueryStart(ctx context.Context, _ *pgx.Conn, d pgx.TraceQueryStartData) context.Context {
	return context.WithValue(ctx, startKey{}, start{at: s.now(), name: QueryName(d.SQL)})
}

// TraceQueryEnd логирует медленный запрос с длительностью.
func (s *Slow) TraceQueryEnd(ctx context.Context, _ *pgx.Conn, d pgx.TraceQueryEndData) {
	st, ok := ctx.Value(startKey{}).(start)
	if !ok {
		return
	}
	el := s.now().Sub(st.at)
	if el < s.Threshold && d.Err == nil {
		return
	}
	l := s.Log
	if l == nil {
		l = slog.Default()
	}
	attrs := []any{"query", st.name, "duration_ms", el.Milliseconds()}
	switch {
	case d.Err != nil && el >= s.Threshold:
		l.Warn("slow sql query failed", append(attrs, "err", d.Err.Error())...)
	case d.Err != nil:
		// быстрые ошибки логирует вызывающий код
	default:
		l.Warn("slow sql query", attrs...)
	}
}

// QueryName — имя sqlc-запроса или «unnamed».
func QueryName(sql string) string {
	line, _, _ := strings.Cut(strings.TrimSpace(sql), "\n")
	if n, ok := strings.CutPrefix(line, "-- name: "); ok {
		if f := strings.Fields(n); len(f) > 0 {
			return f[0]
		}
	}
	return "unnamed"
}
