// Package mediajob — очередь задач media-worker поверх таблицы media_jobs (ADR 0011):
// захват FOR UPDATE SKIP LOCKED, аренда с продлением, повтор с backoff, завершение только своей задачи.
package mediajob

import (
	"context"
	"errors"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"goanime/internal/db"
)

// Параметры очереди (ADR 0011).
const (
	Lease      = 60 * time.Second // срок аренды
	ExtendEach = 20 * time.Second // продление
	MaxBackoff = time.Hour
	baseDelay  = 30 * time.Second
	maxErrLen  = 500
)

// ErrLost — задача больше не наша: отменена, исходник заменён/удалён или аренду перехватили.
var ErrLost = errors.New("mediajob: задача отменена или перехвачена")

// Permanent — ошибка входных данных: повторять бессмысленно, задача сразу failed.
type Permanent struct{ Msg string }

func (p Permanent) Error() string { return p.Msg }

// Job — захваченная задача.
type Job struct {
	ID          int64
	Kind        string
	SourceID    int64
	Attempt     int
	MaxAttempts int
}

// Queue — операции воркера; Worker — имя для locked_by (хост:pid).
type Queue struct {
	Q      *db.Queries
	Worker string
}

// Backoff — задержка перед попыткой attempt+1: 30 с · 4^(attempt−1), не больше часа.
func Backoff(attempt int) time.Duration {
	d := baseDelay
	for i := 1; i < attempt && d < MaxBackoff; i++ {
		d *= 4
	}
	return min(d, MaxBackoff)
}

// Claim завершает задачи с истёкшей арендой и исчерпанными попытками, затем берёт следующую.
// (nil, nil) — задач нет.
func (q Queue) Claim(ctx context.Context) (*Job, []int64, error) {
	expired, err := q.Q.WorkerFailExpired(ctx)
	if err != nil {
		return nil, nil, err
	}
	r, err := q.Q.WorkerClaim(ctx, db.WorkerClaimParams{Worker: txt(q.Worker), LeaseSeconds: int32(Lease / time.Second)})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, expired, nil
	}
	if err != nil {
		return nil, expired, err
	}
	return &Job{ID: r.ID, Kind: r.Kind, SourceID: r.SourceID, Attempt: int(r.Attempts), MaxAttempts: int(r.MaxAttempts)}, expired, nil
}

// Extend продлевает аренду; ErrLost — задача больше не наша.
func (q Queue) Extend(ctx context.Context, id int64) error {
	n, err := q.Q.WorkerExtend(ctx, db.WorkerExtendParams{ID: id, Worker: txt(q.Worker), LeaseSeconds: int32(Lease / time.Second)})
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrLost
	}
	return nil
}

// Succeed отмечает задачу выполненной.
func (q Queue) Succeed(ctx context.Context, id int64) error {
	return lost(q.Q.WorkerSucceed(ctx, db.WorkerSucceedParams{ID: id, Worker: txt(q.Worker)}))
}

// Fail: Permanent или исчерпанные попытки — failed; иначе — снова queued с backoff.
// Возвращает true, если задача будет повторена.
func (q Queue) Fail(ctx context.Context, j *Job, cause error) (bool, error) {
	msg := SafeError(cause)
	var p Permanent
	if errors.As(cause, &p) || j.Attempt >= j.MaxAttempts {
		return false, lost(q.Q.WorkerFail(ctx, db.WorkerFailParams{ID: j.ID, Worker: txt(q.Worker), Error: txt(msg)}))
	}
	delay := int32(Backoff(j.Attempt) / time.Second)
	return true, lost(q.Q.WorkerRetryLater(ctx, db.WorkerRetryLaterParams{ID: j.ID, Worker: txt(q.Worker), Error: txt(msg), DelaySeconds: delay}))
}

func txt(s string) pgtype.Text { return pgtype.Text{String: s, Valid: true} }

func lost(n int64, err error) error {
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrLost
	}
	return nil
}

// SafeError — текст ошибки для last_error: Permanent — как есть, прочее — общий текст
// (сообщения ОС и ffmpeg могут содержать пути); валидный UTF-8, не длиннее 500 символов.
func SafeError(err error) string {
	var p Permanent
	msg := "внутренняя ошибка обработки (подробности в журнале воркера)"
	switch {
	case errors.As(err, &p):
		msg = p.Msg
	case errors.Is(err, context.DeadlineExceeded):
		msg = "превышено время обработки"
	}
	if !utf8.ValidString(msg) {
		msg = "ошибка обработки"
	}
	if utf8.RuneCountInString(msg) > maxErrLen {
		msg = string([]rune(msg)[:maxErrLen])
	}
	return msg
}
