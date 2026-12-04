// Package inactive — письма-предупреждения перед удалением неактивного аккаунта зрителя (ADR 0086).
// Очередь inactive_account_warnings ставит bin/admin retention-purge; этот воркер в goanime только
// отправляет. Отметка inactive_warned_at у учётки ставится лишь после успешной отправки и только если
// цикл неактивности тот же (вход после постановки письмо отменяет), поэтому удаление без
// отправленного предупреждения невозможно, а повторное письмо в том же цикле — тоже.
package inactive

import (
	"context"
	"errors"
	"html"
	"log/slog"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"goanime/internal/db"
	"goanime/internal/i18n"
	"goanime/internal/logsafe"
	"goanime/internal/mail"
)

// DB — пул с транзакциями.
type DB interface {
	db.DBTX
	Begin(ctx context.Context) (pgx.Tx, error)
}

// Service — отправка писем-предупреждений.
type Service struct {
	DB      DB
	Mail    mail.Sender
	BaseURL string
	// MinInterval — пауза между письмами (по умолчанию 2 с: письма не срочные, SMTP хостера общий).
	MinInterval time.Duration
	Now         func() time.Time
	Sleep       func(time.Duration)

	mu   sync.Mutex
	last time.Time
}

const (
	// MaxAttempts — после стольких неудачных попыток письмо «failed»: учётка не удаляется.
	MaxAttempts = 6
	pollIdle    = 30 * time.Second
	maxErrLen   = 500
	loginPath   = "/account/login"
)

func (s *Service) clock() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

func (s *Service) pause(d time.Duration) {
	if d <= 0 {
		return
	}
	if s.Sleep != nil {
		s.Sleep(d)
		return
	}
	time.Sleep(d)
}

// ProcessOne обрабатывает одно задание. did=false — очередь пуста.
func (s *Service) ProcessOne(ctx context.Context) (did bool, err error) {
	job, err := db.New(s.DB).ClaimInactiveWarning(ctx)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return false, nil
		}
		return false, err
	}
	return true, s.deliver(ctx, job)
}

func (s *Service) deliver(ctx context.Context, job db.ClaimInactiveWarningRow) error {
	q := db.New(s.DB)
	finish := func(state, reason string) error {
		return q.FinishInactiveWarning(ctx, db.FinishInactiveWarningParams{ID: job.ID, State: state, LastError: errText(reason)})
	}
	if job.Attempts > MaxAttempts {
		return finish("failed", "превышено число попыток")
	}
	row, err := q.GetInactiveWarningMail(ctx, job.ViewerID)
	if errors.Is(err, pgx.ErrNoRows) {
		return finish("cancelled", "учётки нет")
	}
	if err != nil {
		return err
	}
	switch {
	case row.Disabled:
		return finish("cancelled", "учётка заблокирована")
	case !row.LastActiveAt.Time.Equal(job.ActiveAt.Time):
		return finish("cancelled", "была активность после постановки")
	case row.InactiveWarnedAt.Valid:
		return finish("cancelled", "предупреждение уже отправлено")
	}
	if s.Mail == nil {
		return s.retryOrFail(ctx, q, job, "почта не настроена")
	}
	s.throttle()
	msg := Compose(ctx, s.BaseURL, row.Email, row.Locale, job.ActiveAt.Time, s.clock().AddDate(0, 0, int(job.WarningDays)))
	if err := s.Mail.Send(ctx, msg); err != nil {
		return s.retryOrFail(ctx, q, job, err.Error())
	}
	// Отправлено: отметка у учётки и задание — атомарно. Если вход случился во время отправки,
	// отметка не ставится (письмо ушло, но удаления по нему не будет — новый цикл).
	tx, err := s.DB.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx) //nolint:errcheck
	qt := db.New(tx)
	if _, err := qt.MarkInactiveWarned(ctx, db.MarkInactiveWarnedParams{ViewerID: job.ViewerID, ActiveAt: job.ActiveAt}); err != nil {
		return err
	}
	if err := qt.FinishInactiveWarningSent(ctx, job.ID); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func (s *Service) retryOrFail(ctx context.Context, q *db.Queries, job db.ClaimInactiveWarningRow, raw string) error {
	msg := clipErr(raw)
	if job.Attempts >= MaxAttempts {
		return q.FinishInactiveWarning(ctx, db.FinishInactiveWarningParams{ID: job.ID, State: "failed", LastError: errText(msg)})
	}
	run := s.clock().Add(backoff(int(job.Attempts)))
	return q.RetryInactiveWarning(ctx, db.RetryInactiveWarningParams{
		ID: job.ID, RunAfter: pgtype.Timestamptz{Time: run, Valid: true}, LastError: errText(msg),
	})
}

func (s *Service) throttle() {
	wait := s.MinInterval
	if wait <= 0 {
		wait = 2 * time.Second
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.clock()
	if !s.last.IsZero() {
		if d := wait - now.Sub(s.last); d > 0 {
			s.pause(d)
			now = s.clock()
		}
	}
	s.last = now
}

// Run — цикл воркера до отмены контекста. Ошибки — в журнал без адресов и токенов.
func (s *Service) Run(ctx context.Context) {
	for {
		if ctx.Err() != nil {
			return
		}
		did, err := s.ProcessOne(ctx)
		if err != nil && ctx.Err() == nil {
			slog.Error("предупреждения о неактивности: обработка задания", "err", logsafe.Scrub(err.Error()))
		}
		if !did {
			s.pause(pollIdle)
		}
	}
}

// backoff: 10 мин, 1 ч, 6 ч, 24 ч … — сбой SMTP не превращается в поток повторов.
func backoff(attempts int) time.Duration {
	switch {
	case attempts <= 1:
		return 10 * time.Minute
	case attempts == 2:
		return time.Hour
	case attempts == 3:
		return 6 * time.Hour
	default:
		return 24 * time.Hour
	}
}

// Compose — письмо на языке учётки: дата последней активности, дата, не раньше которой аккаунт
// удалится, и ссылка на вход. Без токенов: ссылка ведёт на обычную форму входа.
func Compose(ctx context.Context, base, to, locale string, lastActive, deleteAfter time.Time) mail.Message {
	lang := i18n.Parse(locale)
	ctx = i18n.With(ctx, lang, "/")
	link := strings.TrimRight(base, "/") + loginPath
	last, del := lastActive.UTC().Format("02.01.2006"), deleteAfter.UTC().Format("02.01.2006")
	return mail.Message{
		To:      to,
		Subject: i18n.T(ctx, "mail.inactive_warning.subject"),
		Text:    i18n.T(ctx, "mail.inactive_warning.body", last, del, link),
		HTML:    i18n.T(ctx, "mail.inactive_warning.html", last, del, html.EscapeString(link)),
	}
}

func clipErr(s string) string {
	s = strings.ToValidUTF8(logsafe.Scrub(s), "")
	if utf8.RuneCountInString(s) > maxErrLen {
		s = string([]rune(s)[:maxErrLen])
	}
	return s
}

func errText(s string) pgtype.Text {
	if s == "" {
		return pgtype.Text{}
	}
	return pgtype.Text{String: s, Valid: true}
}
