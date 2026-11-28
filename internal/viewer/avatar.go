package viewer

// Премодерация аватаров (ADR 0076, флаг avatar_premoderation).
// viewer_users.avatar_key — одобренный аватар (его видят все); avatar_pending_key — заявка на проверке,
// публично не показывается. Файлы удаляет вызывающий (сервер).

import (
	"context"
	"errors"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"

	"goanime/internal/db"
)

const (
	// AvatarReasonMin/Max — длина причины отклонения в символах (как CHECK в 00043 — до 300).
	AvatarReasonMin = 3
	AvatarReasonMax = 300
	// PendingStaleAge — заявки в очереди старше этого срока считаются застрявшими (ADR 0079).
	// Файлы и строки не удаляются автоматически; метрика и алерт предупреждают персонал.
	PendingStaleAge = 7 * 24 * time.Hour
)

var (
	// ErrAvatarStale — заявка уже обработана или заменена владельцем.
	ErrAvatarStale = errors.New("viewer: заявка на аватар уже изменена")
	// ErrAvatarReason — причина отклонения не подходит (длина, управляющие символы).
	ErrAvatarReason = errors.New("viewer: причина отклонения не подходит")
)

// AvatarChange — что изменилось у владельца: файлы старых ключей удаляет вызывающий.
type AvatarChange struct {
	OldApproved string // прежний одобренный (не равен новому)
	OldPending  string // прежняя заявка (заменена или сброшена)
	Pending     bool   // новый файл ждёт проверки
}

// PendingAvatar — строка очереди модерации (без почты).
type PendingAvatar struct {
	UserID      int64
	Nickname    string
	Key         string
	At          time.Time
	HasApproved bool
}

// NormalizeAvatarReason — причина отклонения: одна строка простого текста, 3–300 символов.
func NormalizeAvatarReason(s string) (string, error) {
	s = strings.Join(strings.Fields(s), " ")
	if !utf8.ValidString(s) {
		return "", ErrAvatarReason
	}
	for _, r := range s {
		if unicode.Is(unicode.Cc, r) {
			return "", ErrAvatarReason
		}
	}
	if n := utf8.RuneCountInString(s); n < AvatarReasonMin || n > AvatarReasonMax {
		return "", ErrAvatarReason
	}
	return s, nil
}

// SubmitAvatar принимает новый файл (key уже записан на диск). premod=true — файл становится заявкой
// и все продолжают видеть прежний одобренный; premod=false — сразу одобрен (флаг выключен).
// Прежняя заявка заменяется, сообщение об отказе сбрасывается.
func (s Service) SubmitAvatar(ctx context.Context, tok, key string, premod bool) (AvatarChange, error) {
	r, err := s.sessionProfile(ctx, tok)
	if err != nil {
		return AvatarChange{}, err
	}
	if !ValidPublicID(key) {
		return AvatarChange{}, ErrNotFound
	}
	var ch AvatarChange
	err = s.tx(ctx, func(q *db.Queries) error {
		st, err := q.GetViewerAvatarStateForUpdate(ctx, r.ID)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNoSession
		}
		if err != nil {
			return err
		}
		ch.OldPending = st.PendingKey
		if premod {
			ch.Pending = true
			return q.SetViewerAvatarPending(ctx, db.SetViewerAvatarPendingParams{ID: r.ID, Column2: key})
		}
		ch.OldApproved = st.AvatarKey
		return q.SetViewerAvatarApproved(ctx, db.SetViewerAvatarApprovedParams{ID: r.ID, Column2: key})
	})
	return ch, err
}

// RemoveAvatar убирает и одобренный аватар, и заявку, и сообщение об отказе.
func (s Service) RemoveAvatar(ctx context.Context, tok string) (AvatarChange, error) {
	r, err := s.sessionProfile(ctx, tok)
	if err != nil {
		return AvatarChange{}, err
	}
	var ch AvatarChange
	err = s.tx(ctx, func(q *db.Queries) error {
		st, err := q.GetViewerAvatarStateForUpdate(ctx, r.ID)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNoSession
		}
		if err != nil {
			return err
		}
		ch.OldApproved, ch.OldPending = st.AvatarKey, st.PendingKey
		return q.SetViewerAvatarApproved(ctx, db.SetViewerAvatarApprovedParams{ID: r.ID, Column2: ""})
	})
	return ch, err
}

// DismissAvatarNotice закрывает сообщение об отказе у владельца.
func (s Service) DismissAvatarNotice(ctx context.Context, tok string) error {
	r, err := s.sessionProfile(ctx, tok)
	if err != nil {
		return err
	}
	return db.New(s.DB).DismissViewerAvatarRejection(ctx, r.ID)
}

// PendingAvatars — очередь на проверку, старые первыми (до 100; заблокированные аккаунты не входят).
func (s Service) PendingAvatars(ctx context.Context) ([]PendingAvatar, error) {
	rows, err := db.New(s.DB).ListPendingAvatars(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]PendingAvatar, 0, len(rows))
	for _, r := range rows {
		out = append(out, PendingAvatar{UserID: r.ID, Nickname: r.Nickname, Key: r.PendingKey, At: r.AvatarPendingAt.Time, HasApproved: r.HasApproved})
	}
	return out, nil
}

// ApproveAvatar делает заявку key аватаром. Возвращает прежний одобренный ключ (файл удаляет вызывающий).
// ErrAvatarStale — заявка уже другая или обработана. Журнал: viewer.avatar_approve, без почты.
func (s Service) ApproveAvatar(ctx context.Context, a Actor, userID int64, key string) (oldApproved string, err error) {
	if !ValidPublicID(key) {
		return "", ErrAvatarStale
	}
	err = s.tx(ctx, func(q *db.Queries) error {
		st, err := q.GetViewerAvatarStateForUpdate(ctx, userID)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrAvatarStale
		}
		if err != nil {
			return err
		}
		if st.PendingKey != key {
			return ErrAvatarStale
		}
		n, err := q.ApproveViewerAvatar(ctx, db.ApproveViewerAvatarParams{ID: userID, Column2: key})
		if err != nil {
			return err
		}
		if n == 0 {
			return ErrAvatarStale
		}
		oldApproved = st.AvatarKey
		return audit(ctx, q, a, "viewer.avatar_approve", userID, map[string]any{"key": key})
	})
	if err != nil {
		return "", err
	}
	return oldApproved, nil
}

// RejectAvatar отклоняет заявку key с причиной; прежний одобренный аватар остаётся. Файл заявки удаляет
// вызывающий. Журнал: viewer.avatar_reject с причиной (текст персонала, без почты).
func (s Service) RejectAvatar(ctx context.Context, a Actor, userID int64, key, reason string) error {
	if !ValidPublicID(key) {
		return ErrAvatarStale
	}
	why, err := NormalizeAvatarReason(reason)
	if err != nil {
		return err
	}
	return s.tx(ctx, func(q *db.Queries) error {
		st, err := q.GetViewerAvatarStateForUpdate(ctx, userID)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrAvatarStale
		}
		if err != nil {
			return err
		}
		if st.PendingKey != key {
			return ErrAvatarStale
		}
		n, err := q.RejectViewerAvatar(ctx, db.RejectViewerAvatarParams{ID: userID, Column2: key, Column3: why})
		if err != nil {
			return err
		}
		if n == 0 {
			return ErrAvatarStale
		}
		return audit(ctx, q, a, "viewer.avatar_reject", userID, map[string]any{"key": key, "reason": why})
	})
}
