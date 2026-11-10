package viewer

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"goanime/internal/auth"
	"goanime/internal/db"
	"goanime/internal/mail"
)

// RegisterOpen — открытая регистрация (флаг open_registration): создаёт неподтверждённый аккаунт,
// шлёт письмо и сразу выдаёт сессию. Занятый подтверждённый адрес — тот же «успех» без письма
// (нет перечисления). Занятый неподтверждённый — новый пароль и новое письмо. Без Mail — ErrMail.
func (s Service) RegisterOpen(ctx context.Context, email, password, ip string) (string, error) {
	p := s.Policy.withDefaults()
	if n, err := s.reserve(ctx, ipKey("vform:", ip)); err != nil {
		return "", err
	} else if n > p.FormLimit {
		return "", ErrThrottled
	}
	if s.Mail == nil {
		return "", ErrMail
	}
	e, ok := NormalizeEmail(email)
	if !ok {
		return "", ErrEmail
	}
	if err := checkPassword(password); err != nil {
		return "", err
	}
	hash, err := auth.HashPassword(password)
	if err != nil {
		return "", err
	}
	stok, err := newToken()
	if err != nil {
		return "", err
	}
	var (
		uid    int64
		sendTo int64
	)
	err = s.tx(ctx, func(q *db.Queries) error {
		u, err := q.GetViewerByEmail(ctx, e)
		if err == nil {
			// Заблокированный или подтверждённый — как «успех», без письма и без сессии (пустой токен).
			if u.Disabled || u.EmailConfirmed {
				return errOpenExists
			}
			n, err := q.SetViewerPasswordIfUnconfirmed(ctx, db.SetViewerPasswordIfUnconfirmedParams{ID: u.ID, PasswordHash: hash})
			if err != nil {
				return err
			}
			if n != 1 {
				return errOpenExists
			}
			// Пароль сменился: прежние сессии (того, кто регистрировался раньше) больше не действуют,
			// иначе они станут подтверждёнными после перехода владельца почты по ссылке (pre-hijacking).
			if _, err := q.RevokeViewerSessions(ctx, u.ID); err != nil {
				return err
			}
			uid, sendTo = u.ID, u.ID
			return q.CreateViewerSession(ctx, db.CreateViewerSessionParams{
				TokenHash: auth.HashToken(stok), UserID: uid, ExpiresAt: ts(s.now().Add(p.SessionTTL)), Device: deviceFrom(ctx)})
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		uid, err = q.CreateViewerUser(ctx, db.CreateViewerUserParams{Email: e, PasswordHash: hash})
		var pe *pgconn.PgError
		if errors.As(err, &pe) && pe.Code == "23505" {
			return errOpenExists
		}
		if err != nil {
			return err
		}
		sendTo = uid
		return q.CreateViewerSession(ctx, db.CreateViewerSessionParams{
			TokenHash: auth.HashToken(stok), UserID: uid, ExpiresAt: ts(s.now().Add(p.SessionTTL)), Device: deviceFrom(ctx)})
	})
	if errors.Is(err, errOpenExists) {
		// Одинаковый ответ: «проверьте почту», без сессии и без письма.
		return "", nil
	}
	if err != nil {
		return "", err
	}
	if sendTo != 0 {
		s.issueConfirm(ctx, sendTo, e)
	}
	return stok, nil
}

// errOpenExists — внутренний: адрес занят подтверждённым/заблокированным (наружу — как успех без сессии).
var errOpenExists = errors.New("viewer: open exists")

// RequestConfirm — письмо подтверждения. Ответ одинаков для любого адреса (nil), кроме лимита с IP;
// лимит писем на адрес срабатывает молча. Письмо только неподтверждённому активному аккаунту.
func (s Service) RequestConfirm(ctx context.Context, email, ip string) error {
	p := s.Policy.withDefaults()
	if n, err := s.reserve(ctx, ipKey("vform:", ip)); err != nil {
		return err
	} else if n > p.FormLimit {
		return ErrThrottled
	}
	e, ok := NormalizeEmail(email)
	if !ok {
		return nil
	}
	if n, err := s.reserve(ctx, emailKey("vcnf:", e)); err != nil || n > p.ConfirmLimit {
		return nil
	}
	u, err := db.New(s.DB).GetViewerByEmail(ctx, e)
	if err != nil || u.Disabled || u.EmailConfirmed {
		return nil
	}
	s.issueConfirm(ctx, u.ID, e)
	return nil
}

// RequestConfirmSession — resend для вошедшего неподтверждённого; чужой/подтверждённый — ErrNotFound/nil.
func (s Service) RequestConfirmSession(ctx context.Context, tok string) error {
	se, err := s.Session(ctx, tok)
	if err != nil {
		return err
	}
	if se.Confirmed {
		return nil
	}
	p := s.Policy.withDefaults()
	if n, err := s.reserve(ctx, emailKey("vcnf:", se.Email)); err != nil || n > p.ConfirmLimit {
		return nil
	}
	s.issueConfirm(ctx, se.UserID, se.Email)
	return nil
}

func (s Service) issueConfirm(ctx context.Context, uid int64, email string) {
	p := s.Policy.withDefaults()
	tok, err := newToken()
	if err != nil {
		return
	}
	err = s.tx(ctx, func(q *db.Queries) error {
		if err := q.ExpireViewerEmailConfirms(ctx, uid); err != nil {
			return err
		}
		return q.CreateViewerEmailConfirm(ctx, db.CreateViewerEmailConfirmParams{
			TokenHash: auth.HashToken(tok), UserID: uid, ExpiresAt: ts(s.now().Add(p.ConfirmTTL))})
	})
	if err != nil {
		return
	}
	link := s.BaseURL + ConfirmPath + "?t=" + tok
	s.send(mail.Message{
		To:      email,
		Subject: "Подтверждение адреса — Hentaiplus",
		Text: "Чтобы подтвердить адрес и смотреть видео, откройте ссылку:\n\n" + link +
			"\n\nСсылка одноразовая и действует 48 часов. Если вы не регистрировались — просто удалите письмо.\n",
	}, "confirm")
}

// CheckConfirm — ссылка ещё действует (для страницы до подтверждения).
func (s Service) CheckConfirm(ctx context.Context, tok string) error {
	if !validToken(tok) {
		return ErrToken
	}
	_, err := db.New(s.DB).CheckViewerEmailConfirm(ctx, auth.HashToken(tok))
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrToken
	}
	return err
}

// ConfirmEmail — гасит ссылку, ставит email_confirmed_at и выдаёт сессию.
func (s Service) ConfirmEmail(ctx context.Context, tok string) (string, error) {
	if !validToken(tok) {
		return "", ErrToken
	}
	p := s.Policy.withDefaults()
	stok, err := newToken()
	if err != nil {
		return "", err
	}
	err = s.tx(ctx, func(q *db.Queries) error {
		uid, err := q.UseViewerEmailConfirm(ctx, auth.HashToken(tok))
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrToken
		}
		if err != nil {
			return err
		}
		u, err := q.GetViewerByID(ctx, uid)
		if errors.Is(err, pgx.ErrNoRows) || (err == nil && u.Disabled) {
			return ErrToken
		}
		if err != nil {
			return err
		}
		if _, err := q.ConfirmViewerEmail(ctx, uid); err != nil {
			return err
		}
		if err := q.ExpireViewerEmailConfirms(ctx, uid); err != nil {
			return err
		}
		// После подтверждения действует только сессия владельца почты, полученная по ссылке:
		// сессии, выданные до подтверждения, не наследуют доступ к HLS.
		if _, err := q.RevokeViewerSessions(ctx, uid); err != nil {
			return err
		}
		return q.CreateViewerSession(ctx, db.CreateViewerSessionParams{
			TokenHash: auth.HashToken(stok), UserID: uid, ExpiresAt: ts(s.now().Add(p.SessionTTL)), Device: deviceFrom(ctx)})
	})
	if err != nil {
		var pe *pgconn.PgError
		if errors.As(err, &pe) && pe.Code == "40001" {
			return "", ErrToken
		}
		return "", err
	}
	return stok, nil
}
