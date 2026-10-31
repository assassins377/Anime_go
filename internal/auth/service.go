package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"goanime/internal/db"
)

var (
	// ErrInvalid — неверное имя/пароль, заблокированная или временно запертая учётка: наружу одно сообщение.
	ErrInvalid = errors.New("auth: неверные учётные данные")
	// ErrThrottled — слишком много неудач с этого адреса (429).
	ErrThrottled = errors.New("auth: слишком много попыток")
	// ErrNoSession — нет действующей сессии.
	ErrNoSession = errors.New("auth: нет сессии")
)

// Store — запросы sqlc, нужные рантайму (реализует *db.Queries).
type Store interface {
	GetAdminUserByUsername(ctx context.Context, username string) (db.GetAdminUserByUsernameRow, error)
	CreateAdminSession(ctx context.Context, arg db.CreateAdminSessionParams) error
	GetAdminSession(ctx context.Context, tokenHash []byte) (db.GetAdminSessionRow, error)
	TouchAdminSession(ctx context.Context, tokenHash []byte) error
	RevokeAdminSession(ctx context.Context, tokenHash []byte) error
	LoginFailures(ctx context.Context, arg db.LoginFailuresParams) (int32, error)
	RecordLoginFailure(ctx context.Context, arg db.RecordLoginFailureParams) error
	ClearLoginFailures(ctx context.Context, key string) error
}

// Policy — сроки и лимиты (нули → значения по умолчанию).
type Policy struct {
	SessionTTL  time.Duration // абсолютный срок сессии
	IdleTimeout time.Duration // простой без запросов
	Window      time.Duration // окно счётчиков неудач
	UserLimit   int           // неудач на имя за окно → вход временно невозможен
	IPLimit     int           // неудач с адреса/подсети за окно → 429
}

func (p Policy) withDefaults() Policy {
	if p.SessionTTL <= 0 {
		p.SessionTTL = 12 * time.Hour
	}
	if p.IdleTimeout <= 0 {
		p.IdleTimeout = 30 * time.Minute
	}
	if p.Window <= 0 {
		p.Window = 15 * time.Minute
	}
	if p.UserLimit <= 0 {
		p.UserLimit = 5
	}
	if p.IPLimit <= 0 {
		p.IPLimit = 20
	}
	return p
}

// Service — вход, проверка и отзыв сессий.
type Service struct {
	Q      Store
	Policy Policy
	Now    func() time.Time // для тестов; nil — time.Now
}

// Session — действующая сессия администратора.
type Session struct {
	UserID   int64
	Username string
}

var usernameRe = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{2,31}$`)

// NormalizeUsername — имя в нижнем регистре без пробелов по краям; ok=false — формат неверен.
func NormalizeUsername(s string) (string, bool) {
	u := strings.ToLower(strings.TrimSpace(s))
	return u, usernameRe.MatchString(u)
}

func (s Service) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

// HashToken — sha256 токена сессии (в БД хранится только он).
func HashToken(tok string) []byte {
	h := sha256.Sum256([]byte(tok))
	return h[:]
}

func newToken() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

func userKey(u string) string {
	h := sha256.Sum256([]byte(u))
	return "user:" + base64.RawURLEncoding.EncodeToString(h[:16])
}

// Login проверяет имя и пароль и создаёт новую сессию. ipKey — адрес или подсеть клиента.
// Все отказы, кроме ErrThrottled, — ErrInvalid (не раскрывает, есть ли такое имя и заперто ли оно).
func (s Service) Login(ctx context.Context, username, password, ipKey string) (string, error) {
	p := s.Policy.withDefaults()
	win := p.Window.Seconds()
	ik := "ip:" + ipKey
	if len(ik) > 100 {
		ik = ik[:100]
	}
	n, err := s.Q.LoginFailures(ctx, db.LoginFailuresParams{Key: ik, WindowSecs: win})
	if err != nil {
		return "", fmt.Errorf("auth: throttle: %w", err)
	}
	if int(n) >= p.IPLimit {
		return "", ErrThrottled
	}
	fail := func(keys ...string) (string, error) {
		for _, k := range keys {
			if err := s.Q.RecordLoginFailure(ctx, db.RecordLoginFailureParams{Key: k, WindowSecs: win}); err != nil {
				return "", fmt.Errorf("auth: throttle: %w", err)
			}
		}
		return "", ErrInvalid
	}
	u, ok := NormalizeUsername(username)
	if !ok || len(password) == 0 || len(password) > MaxPasswordLen {
		_, _ = VerifyPassword(password, dummyHash)
		return fail(ik)
	}
	uk := userKey(u)
	locked := false
	if n, err := s.Q.LoginFailures(ctx, db.LoginFailuresParams{Key: uk, WindowSecs: win}); err != nil {
		return "", fmt.Errorf("auth: throttle: %w", err)
	} else if int(n) >= p.UserLimit {
		locked = true
	}
	row, err := s.Q.GetAdminUserByUsername(ctx, u)
	hash := row.PasswordHash
	if err != nil {
		if !errors.Is(err, pgx.ErrNoRows) {
			return "", fmt.Errorf("auth: user: %w", err)
		}
		hash = dummyHash
	}
	match, verr := VerifyPassword(password, hash)
	if err != nil || verr != nil || !match || row.Disabled || locked {
		return fail(ik, uk)
	}
	tok, err := newToken()
	if err != nil {
		return "", err
	}
	if err := s.Q.CreateAdminSession(ctx, db.CreateAdminSessionParams{TokenHash: HashToken(tok), UserID: row.ID,
		ExpiresAt: pgtype.Timestamptz{Time: s.now().Add(p.SessionTTL), Valid: true}}); err != nil {
		return "", fmt.Errorf("auth: session: %w", err)
	}
	if err := s.Q.ClearLoginFailures(ctx, uk); err != nil {
		return "", fmt.Errorf("auth: throttle: %w", err)
	}
	return tok, nil
}

// Session проверяет токен: не отозван, пользователь активен, не истёк абсолютный срок и простой.
// Продлевает last_seen не чаще раза в минуту.
func (s Service) Session(ctx context.Context, tok string) (Session, error) {
	if len(tok) != 43 {
		return Session{}, ErrNoSession
	}
	p := s.Policy.withDefaults()
	h := HashToken(tok)
	r, err := s.Q.GetAdminSession(ctx, h)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return Session{}, ErrNoSession
		}
		return Session{}, fmt.Errorf("auth: session: %w", err)
	}
	now := s.now()
	if !r.ExpiresAt.Valid || !now.Before(r.ExpiresAt.Time) || !r.LastSeenAt.Valid || now.Sub(r.LastSeenAt.Time) >= p.IdleTimeout {
		_ = s.Q.RevokeAdminSession(ctx, h)
		return Session{}, ErrNoSession
	}
	if now.Sub(r.LastSeenAt.Time) >= time.Minute {
		if err := s.Q.TouchAdminSession(ctx, h); err != nil {
			return Session{}, fmt.Errorf("auth: touch: %w", err)
		}
	}
	return Session{UserID: r.UserID, Username: r.Username}, nil
}

// Logout отзывает сессию (идемпотентно).
func (s Service) Logout(ctx context.Context, tok string) error {
	if tok == "" {
		return nil
	}
	return s.Q.RevokeAdminSession(ctx, HashToken(tok))
}
