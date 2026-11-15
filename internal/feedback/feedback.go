// Package feedback — форма обратной связи с номером обращения (L3, этап 4; ADR 0019).
// Публичного просмотра обращений нет: номер показывается автору один раз и служит только ссылкой
// в переписке. Обращения читает и обрабатывает администратор (manage.Service, журнал действий).
package feedback

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"

	"goanime/internal/db"
	"goanime/internal/i18n"
	"goanime/internal/viewer"
)

// Categories — допустимые категории (совпадают с CHECK в 00020), порядок — как в форме.
var Categories = []string{"question", "suggestion", "bug", "other"}

// States — состояния обращения (CHECK в 00034). spam сохранён (ADR 0019).
var States = []string{"new", "answered", "closed", "spam"}

// ManualStates — сотрудник выставляет вручную; answered ставится только после отправленного ответа.
var ManualStates = []string{"new", "closed", "spam"}

// Пределы полей (совпадают с CHECK в 00020).
const (
	SubjectMin, SubjectMax = 3, 120
	BodyMin, BodyMax       = 10, 5000
	NoteMax                = 2000
)

// Лимит отправок с одного IP (подсеть /64 для IPv6 — как у остальных форм): 5 за 15 минут.
// Антиспам и квоты полностью — L4 (docs/spec/L4.md).
const (
	SubmitLimit  = 5
	SubmitWindow = 15 * 60
)

var (
	// ErrThrottled — превышен лимит отправок с адреса.
	ErrThrottled = errors.New("feedback: слишком много обращений")
)

// Invalid — ошибки полей формы (ключ — имя поля).
type Invalid map[string]string

func (Invalid) Error() string { return "feedback: неверные поля" }

// Input — поля формы как пришли из запроса (DTO с allowlist полей).
type Input struct {
	Category, Subject, Body, Email string
}

// DB — пул или соединение.
type DB interface {
	db.DBTX
}

// Service — приём обращений под ролью приложения.
type Service struct {
	DB DB
}

func in(v string, set []string) bool {
	for _, s := range set {
		if s == v {
			return true
		}
	}
	return false
}

// Clean обрезает пробелы и запрещает управляющие символы (в многострочном — кроме \n и \t).
func Clean(s string, multiline bool) (string, bool) {
	s = strings.TrimSpace(strings.ReplaceAll(s, "\r\n", "\n"))
	if !utf8.ValidString(s) {
		return s, false
	}
	for _, r := range s {
		if (r < 0x20 && !(multiline && (r == '\n' || r == '\t'))) || r == 0x7f || r == 0x2028 || r == 0x2029 {
			return s, false
		}
	}
	return s, true
}

// Validate проверяет форму на сервере; возвращает нормализованные значения или Invalid.
func (in_ Input) Validate(ctx context.Context) (Input, error) {
	bad := Invalid{}
	out := Input{Category: in_.Category}
	if !in(in_.Category, Categories) {
		bad["category"] = i18n.T(ctx, "error.feedback_category")
	}
	var ok bool
	out.Subject, ok = Clean(in_.Subject, false)
	if n := utf8.RuneCountInString(out.Subject); !ok || n < SubjectMin || n > SubjectMax {
		bad["subject"] = i18n.T(ctx, "error.feedback_subject", SubjectMin, SubjectMax)
	}
	out.Body, ok = Clean(in_.Body, true)
	if n := utf8.RuneCountInString(out.Body); !ok || n < BodyMin || n > BodyMax {
		bad["body"] = i18n.T(ctx, "error.feedback_body", BodyMin, BodyMax)
	}
	if e := strings.TrimSpace(in_.Email); e != "" {
		ne, ok := viewer.NormalizeEmail(e)
		if !ok {
			bad["email"] = i18n.T(ctx, "error.feedback_email")
		}
		out.Email = ne
	}
	if len(bad) > 0 {
		out.Email = strings.TrimSpace(in_.Email)
		return out, bad
	}
	return out, nil
}

// refAlphabet — base32 Crockford без I, L, O, U (совпадает с CHECK в 00020).
const refAlphabet = "0123456789ABCDEFGHJKMNPQRSTVWXYZ"

// NewRef — случайный номер обращения FB-XXXXXXXX (40 бит из crypto/rand).
func NewRef() string {
	var b [8]byte
	_, _ = rand.Read(b[:]) // crypto/rand.Read не возвращает ошибку (Go 1.24+)
	out := []byte("FB-")
	for _, x := range b {
		out = append(out, refAlphabet[x&31])
	}
	return string(out)
}

func throttleKey(ip string) string {
	k := "fb:" + ip
	if len(k) > 100 {
		k = k[:100]
	}
	return k
}

// Submit проверяет форму, лимит с адреса и сохраняет обращение. viewerID — из сессии зрителя
// (0 — гость); из формы владелец не принимается. Возвращает номер обращения.
func (s Service) Submit(ctx context.Context, in_ Input, viewerID int64, ip string) (string, error) {
	v, err := in_.Validate(ctx)
	if err != nil {
		return "", err
	}
	q := db.New(s.DB)
	n, err := q.ReserveLoginAttempt(ctx, db.ReserveLoginAttemptParams{Key: throttleKey(ip), WindowSecs: SubmitWindow})
	if err != nil {
		return "", fmt.Errorf("feedback: throttle: %w", err)
	}
	if n > SubmitLimit {
		return "", ErrThrottled
	}
	loc := "ru"
	if i18n.LangFrom(ctx) == i18n.EN {
		loc = "en"
	}
	p := db.InsertFeedbackParams{Category: v.Category, Subject: v.Subject, Body: v.Body, Locale: loc,
		ReplyEmail: pgtype.Text{String: v.Email, Valid: v.Email != ""}, ViewerID: pgtype.Int8{Int64: viewerID, Valid: viewerID > 0}}
	for range 3 { // совпадение 40-битного номера маловероятно; повтор на нарушение UNIQUE
		p.Ref = NewRef()
		if _, err = q.InsertFeedback(ctx, p); err == nil {
			return p.Ref, nil
		}
		var pe *pgconn.PgError
		if !errors.As(err, &pe) || pe.Code != "23505" {
			break
		}
	}
	return "", fmt.Errorf("feedback: insert: %w", err)
}
