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
	ReserveLoginAttempt(ctx context.Context, arg db.ReserveLoginAttemptParams) (int32, error)
	RefundLoginAttempt(ctx context.Context, key string) error
	ClearLoginFailures(ctx context.Context, key string) error
	CreateAdminSessionMFA(ctx context.Context, arg db.CreateAdminSessionMFAParams) error
	SetSessionTOTPPending(ctx context.Context, arg db.SetSessionTOTPPendingParams) error
	EnableAdminTOTP(ctx context.Context, arg db.EnableAdminTOTPParams) (int64, error)
	UseTOTPStep(ctx context.Context, arg db.UseTOTPStepParams) (int64, error)
	UseRecoveryCode(ctx context.Context, arg db.UseRecoveryCodeParams) (int64, error)
	CountAdminPasskeys(ctx context.Context, userID int64) (int32, error)
}

// Policy — сроки и лимиты (нули → значения по умолчанию).
type Policy struct {
	SessionTTL  time.Duration // абсолютный срок сессии
	IdleTimeout time.Duration // простой без запросов
	Window      time.Duration // окно счётчиков неудач
	UserLimit   int           // неудач на имя за окно → вход временно невозможен
	IPLimit     int           // неудач с адреса/подсети за окно → 429
	MFALimit    int           // неверных кодов второго фактора на учётку за окно → сессия отзывается, 429
	// PasskeyRequired — APP_ADMIN_PASSKEY_REQUIRED (ADR 0027): учётка с ключом входит только ключом;
	// учётка без ключа — по коду как «контролируемый резерв» (короткая сессия, auth_method=totp_fallback).
	PasskeyRequired bool
	// FallbackTTL — абсолютный срок сессии, повышенной кодом при PasskeyRequired (APP_ADMIN_FALLBACK_TTL).
	FallbackTTL time.Duration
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
	if p.MFALimit <= 0 {
		p.MFALimit = 5
	}
	if p.FallbackTTL <= 0 {
		p.FallbackTTL = time.Hour
	}
	return p
}

// Service — вход, проверка и отзыв сессий.
type Service struct {
	Q Store
	// Verify — проверка пароля (nil — VerifyPassword); подменяется в тестах, чтобы считать проверки Argon2id.
	Verify func(password, encoded string) (bool, error)
	Box    *Box // шифрование секретов TOTP (APP_TOTP_KEY); nil — второй фактор недоступен
	Policy Policy
	Now    func() time.Time // для тестов; nil — time.Now
}

// Session — действующая сессия администратора.
type Session struct {
	UserID   int64
	Username string
	MFA      bool // второй фактор подтверждён в этой сессии
	HasTOTP  bool // у учётки включён TOTP (иначе — обязательная настройка)
	// Role — роль учётки (RoleAdmin | RoleModerator); права — Can(Role, …).
	Role string
	// AuthMethod — чем повышена сессия (MethodTOTP, MethodRecovery, MethodPasskey, MethodTOTPFallback); пусто — не повышена.
	AuthMethod string

	hash    []byte
	expires time.Time
	pending []byte
	secret  []byte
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
	// Попытка резервируется атомарно до Argon2id (ADR 0005): параллельные запросы не обходят лимит.
	reserve := func(k string) (int, error) {
		n, err := s.Q.ReserveLoginAttempt(ctx, db.ReserveLoginAttemptParams{Key: k, WindowSecs: win})
		if err != nil {
			return 0, fmt.Errorf("auth: throttle: %w", err)
		}
		return int(n), nil
	}
	n, err := reserve(ik)
	if err != nil {
		return "", err
	}
	if n > p.IPLimit {
		return "", ErrThrottled
	}
	u, ok := NormalizeUsername(username)
	if !ok || len(password) == 0 || len(password) > MaxPasswordLen {
		_, _ = s.verify(password, dummyHash)
		return "", ErrInvalid
	}
	uk := userKey(u)
	if n, err := reserve(uk); err != nil {
		return "", err
	} else if n > p.UserLimit {
		// Имя заперто: настоящий хеш не проверяем, время ответа — как у обычной проверки, ответ тот же.
		_, _ = s.verify(password, dummyHash)
		return "", ErrInvalid
	}
	row, err := s.Q.GetAdminUserByUsername(ctx, u)
	hash := row.PasswordHash
	if err != nil {
		if !errors.Is(err, pgx.ErrNoRows) {
			return "", fmt.Errorf("auth: user: %w", err)
		}
		hash = dummyHash
	}
	match, verr := s.verify(password, hash)
	if err != nil || verr != nil || !match || row.Disabled {
		return "", ErrInvalid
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
	if err := s.Q.RefundLoginAttempt(ctx, ik); err != nil {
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
	return Session{UserID: r.UserID, Username: r.Username, MFA: r.MfaAt.Valid && r.TotpSecret != nil, HasTOTP: r.TotpSecret != nil,
		Role: r.Role, AuthMethod: r.AuthMethod.String, hash: h, expires: r.ExpiresAt.Time, pending: r.TotpPending, secret: r.TotpSecret}, nil
}

// Logout отзывает сессию (идемпотентно).
func (s Service) Logout(ctx context.Context, tok string) error {
	if tok == "" {
		return nil
	}
	return s.Q.RevokeAdminSession(ctx, HashToken(tok))
}

var (
	// ErrMFAState — действие не подходит к состоянию сессии (уже повышена, TOTP уже включён или ещё нет).
	ErrMFAState = errors.New("auth: неподходящее состояние второго фактора")
	// ErrPasskeyOnly — APP_ADMIN_PASSKEY_REQUIRED: у учётки есть ключ, вход по коду запрещён (ADR 0027).
	ErrPasskeyOnly = errors.New("auth: вход только с ключом доступа")
	errNoBox       = errors.New("auth: APP_TOTP_KEY не задан")
)

// elevate — ротация при повышении привилегий: новая сессия с mfa_at и способом входа, тот же абсолютный
// срок (для резервного входа по коду — не дольше FallbackTTL); старая отозвана.
func (s Service) elevate(ctx context.Context, se Session, method string) (string, error) {
	tok, err := newToken()
	if err != nil {
		return "", err
	}
	exp := se.expires
	if method == MethodTOTPFallback {
		if lim := s.now().Add(s.Policy.withDefaults().FallbackTTL); lim.Before(exp) {
			exp = lim
		}
	}
	if err := s.Q.CreateAdminSessionMFA(ctx, db.CreateAdminSessionMFAParams{TokenHash: HashToken(tok), UserID: se.UserID,
		ExpiresAt: pgtype.Timestamptz{Time: exp, Valid: true}, AuthMethod: pgtype.Text{String: method, Valid: true}}); err != nil {
		return "", fmt.Errorf("auth: mfa session: %w", err)
	}
	if err := s.Q.RevokeAdminSession(ctx, se.hash); err != nil {
		return "", fmt.Errorf("auth: revoke: %w", err)
	}
	return tok, nil
}

func (s Service) verify(password, encoded string) (bool, error) {
	if s.Verify != nil {
		return s.Verify(password, encoded)
	}
	return VerifyPassword(password, encoded)
}

func mfaKey(uid int64) string { return fmt.Sprintf("mfa:%d", uid) }

// keyOnly — при PasskeyRequired у учётки есть хотя бы один ключ: вход по коду запрещён.
func (s Service) keyOnly(ctx context.Context, uid int64) (bool, error) {
	if !s.Policy.PasskeyRequired {
		return false, nil
	}
	n, err := s.Q.CountAdminPasskeys(ctx, uid)
	if err != nil {
		return false, fmt.Errorf("auth: passkeys: %w", err)
	}
	return n > 0, nil
}

// codeMethod — способ входа по коду: при PasskeyRequired — контролируемый резерв.
func (s Service) codeMethod(m string) string {
	if s.Policy.PasskeyRequired {
		return MethodTOTPFallback
	}
	return m
}

// mfaGuard атомарно резервирует попытку ввода кода до проверки; при превышении лимита отзывает сессию
// (снова нужен пароль). Успех обнуляет счётчик (ClearLoginFailures).
func (s Service) mfaGuard(ctx context.Context, se Session) error {
	p := s.Policy.withDefaults()
	n, err := s.Q.ReserveLoginAttempt(ctx, db.ReserveLoginAttemptParams{Key: mfaKey(se.UserID), WindowSecs: p.Window.Seconds()})
	if err != nil {
		return fmt.Errorf("auth: throttle: %w", err)
	}
	if int(n) > p.MFALimit {
		_ = s.Q.RevokeAdminSession(ctx, se.hash)
		return ErrThrottled
	}
	return nil
}

// mfaFail — неверный код; попытка уже учтена в mfaGuard.
func (s Service) mfaFail(context.Context, Session) error { return ErrInvalid }

// Enrollment — данные для настройки TOTP.
type Enrollment struct {
	URI    string // otpauth:// для QR
	Secret string // base32 группами — для ручного ввода
}

// BeginEnroll выдаёт (или повторно показывает) секрет настройки для сессии без второго фактора и учётки без TOTP.
// Секрет хранится в сессии зашифрованным до подтверждения кодом.
func (s Service) BeginEnroll(ctx context.Context, tok string) (Enrollment, error) {
	if s.Box == nil {
		return Enrollment{}, errNoBox
	}
	se, err := s.Session(ctx, tok)
	if err != nil {
		return Enrollment{}, err
	}
	if se.MFA || se.HasTOTP {
		return Enrollment{}, ErrMFAState
	}
	var secret []byte
	if se.pending != nil {
		if secret, err = s.Box.Open(se.UserID, se.pending); err != nil {
			return Enrollment{}, err
		}
	} else {
		secret = make([]byte, secretLen)
		if _, err := rand.Read(secret); err != nil {
			return Enrollment{}, err
		}
		sealed, err := s.Box.Seal(se.UserID, secret)
		if err != nil {
			return Enrollment{}, err
		}
		if err := s.Q.SetSessionTOTPPending(ctx, db.SetSessionTOTPPendingParams{TokenHash: se.hash, TotpPending: sealed}); err != nil {
			return Enrollment{}, fmt.Errorf("auth: pending: %w", err)
		}
	}
	return Enrollment{URI: OTPAuthURI(se.Username, secret), Secret: FormatSecret(secret)}, nil
}

// CompleteEnroll проверяет код от приложения, включает TOTP, сохраняет хеши кодов восстановления
// и повышает сессию. Коды восстановления возвращаются один раз.
func (s Service) CompleteEnroll(ctx context.Context, tok, code string) (string, []string, error) {
	if s.Box == nil {
		return "", nil, errNoBox
	}
	se, err := s.Session(ctx, tok)
	if err != nil {
		return "", nil, err
	}
	if se.MFA || se.HasTOTP || se.pending == nil {
		return "", nil, ErrMFAState
	}
	if err := s.mfaGuard(ctx, se); err != nil {
		return "", nil, err
	}
	secret, err := s.Box.Open(se.UserID, se.pending)
	if err != nil {
		return "", nil, err
	}
	step := matchTOTP(secret, NormalizeCode(code), s.now())
	if step < 0 {
		return "", nil, s.mfaFail(ctx, se)
	}
	codes, hashes, err := newRecoveryCodes()
	if err != nil {
		return "", nil, err
	}
	n, err := s.Q.EnableAdminTOTP(ctx, db.EnableAdminTOTPParams{Secret: se.pending, Step: step, UserID: se.UserID, CodeHashes: hashes})
	if err != nil {
		return "", nil, fmt.Errorf("auth: enable totp: %w", err)
	}
	if n == 0 {
		return "", nil, ErrMFAState
	}
	_ = s.Q.ClearLoginFailures(ctx, mfaKey(se.UserID))
	// Учётка с ключом при PasskeyRequired (например, после totp-reset): TOTP включён, но вход — только ключом,
	// сессия не повышается.
	if ko, err := s.keyOnly(ctx, se.UserID); err != nil {
		return "", nil, err
	} else if ko {
		return tok, codes, nil
	}
	ntok, err := s.elevate(ctx, se, s.codeMethod(MethodTOTP))
	if err != nil {
		return "", nil, err
	}
	return ntok, codes, nil
}

// VerifyMFA принимает код TOTP (6 цифр, каждый шаг — один раз) или одноразовый код восстановления
// и повышает сессию.
func (s Service) VerifyMFA(ctx context.Context, tok, code string) (string, error) {
	if s.Box == nil {
		return "", errNoBox
	}
	se, err := s.Session(ctx, tok)
	if err != nil {
		return "", err
	}
	if se.MFA || !se.HasTOTP {
		return "", ErrMFAState
	}
	// До проверки кода: код восстановления не расходуется, попытка не учитывается.
	if ko, err := s.keyOnly(ctx, se.UserID); err != nil {
		return "", err
	} else if ko {
		return "", ErrPasskeyOnly
	}
	if err := s.mfaGuard(ctx, se); err != nil {
		return "", err
	}
	method, err := s.checkCode(ctx, se, code)
	if err != nil {
		return "", err
	}
	if method == "" {
		return "", s.mfaFail(ctx, se)
	}
	ntok, err := s.elevate(ctx, se, s.codeMethod(method))
	if err != nil {
		return "", err
	}
	_ = s.Q.ClearLoginFailures(ctx, mfaKey(se.UserID))
	return ntok, nil
}

// checkCode — код TOTP (шаг однократно) или одноразовый код восстановления; попытка уже учтена mfaGuard.
// Возвращает способ (MethodTOTP | MethodRecovery) или "" — код не подошёл.
func (s Service) checkCode(ctx context.Context, se Session, code string) (string, error) {
	c := NormalizeCode(code)
	if looksLikeRecovery(c) {
		n, err := s.Q.UseRecoveryCode(ctx, db.UseRecoveryCodeParams{UserID: se.UserID, CodeHash: RecoveryHash(c)})
		if err != nil {
			return "", fmt.Errorf("auth: recovery: %w", err)
		}
		if n != 1 {
			return "", nil
		}
		return MethodRecovery, nil
	}
	secret, err := s.Box.Open(se.UserID, se.secret)
	if err != nil {
		return "", err
	}
	step := matchTOTP(secret, c, s.now())
	if step < 0 {
		return "", nil
	}
	n, err := s.Q.UseTOTPStep(ctx, db.UseTOTPStepParams{Step: step, UserID: se.UserID})
	if err != nil {
		return "", fmt.Errorf("auth: totp step: %w", err)
	}
	if n != 1 {
		return "", nil // код этого или более раннего шага уже использован (повтор)
	}
	return MethodTOTP, nil
}

// Reauth — повторная проверка второго фактора перед критическим действием (удаление, снятие с публикации;
// ADR 0007). Только для повышенной сессии; тот же лимит и защита от повтора, что у /admin/totp.
// Неверный код — ErrInvalid; превышение лимита — ErrThrottled и отзыв сессии.
func (s Service) Reauth(ctx context.Context, tok, code string) error {
	if s.Box == nil {
		return errNoBox
	}
	se, err := s.Session(ctx, tok)
	if err != nil {
		return err
	}
	if !se.MFA {
		return ErrMFAState
	}
	if err := s.mfaGuard(ctx, se); err != nil {
		return err
	}
	method, err := s.checkCode(ctx, se, code)
	if err != nil {
		return err
	}
	if method == "" {
		return s.mfaFail(ctx, se)
	}
	_ = s.Q.ClearLoginFailures(ctx, mfaKey(se.UserID))
	return nil
}
