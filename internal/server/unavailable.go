package server

import (
	"context"
	"errors"
	"net"
	"syscall"

	"github.com/jackc/pgx/v5/pgconn"
)

// RetryAfterSeconds — значение Retry-After для 503 при недоступной БД.
const RetryAfterSeconds = "30"

// dbUnavailable: ошибка вызвана недоступностью БД (нет соединения, таймаут, БД закрывается),
// а не ошибкой запроса или данных. Такие ошибки отдаются как 503 с Retry-After.
func dbUnavailable(err error) bool {
	if err == nil {
		return false
	}
	var ce *pgconn.ConnectError
	var ne net.Error
	var pe *pgconn.PgError
	switch {
	case errors.As(err, &ce), errors.Is(err, context.DeadlineExceeded), pgconn.Timeout(err),
		errors.Is(err, syscall.ECONNREFUSED), errors.Is(err, syscall.ECONNRESET), errors.As(err, &ne):
		return true
	case errors.As(err, &pe):
		// 57P01–57P03: admin_shutdown, crash_shutdown, cannot_connect_now; 53300: too_many_connections.
		switch pe.Code {
		case "57P01", "57P02", "57P03", "53300":
			return true
		}
	}
	return false
}
