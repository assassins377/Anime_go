// Package viewer — аккаунты зрителей (L2 ADR 0014, L3 ADR 0016/0018): приглашения, открытая
// регистрация за флагом, подтверждение email, вход, сессии, сброс и смена пароля.
// Отдельно от администраторов. Токены — 32 случайных байта; в БД только sha256. Ответы входа,
// сброса и resend не выдают, есть ли адрес; попытки — в login_throttle до Argon2id.
package viewer

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"

	"goanime/internal/auth"
	"goanime/internal/db"
	"goanime/internal/logsafe"
	"goanime/internal/mail"
)

var (
	// ErrInvalid — неверный адрес или пароль (одинаково для несуществующего адреса).
	ErrInvalid = errors.New("viewer: неверный адрес или пароль")
	// ErrThrottled — превышен лимит попыток.
	ErrThrottled = errors.New("viewer: слишком много попыток")
	// ErrNoSession — нет действующей сессии.
	ErrNoSession = errors.New("viewer: нет сессии")
	// ErrToken — ссылка приглашения или сброса недействительна, истекла или уже использована.
	ErrToken = errors.New("viewer: ссылка недействительна")
	// ErrPassword — пароль не подходит по длине.
	ErrPassword = errors.New("viewer: пароль не подходит")
	// ErrEmail — адрес в неверном формате.
	ErrEmail = errors.New("viewer: неверный адрес")
	// ErrExists — зритель с таким адресом уже есть (только для администратора).
	ErrExists = errors.New("viewer: адрес уже зарегистрирован")
	// ErrNotFound — нет такого приглашения/зрителя или действие уже выполнено.
	ErrNotFound = errors.New("viewer: не найдено")
	// ErrMail — почта не настроена (открытая регистрация без APP_MAIL).
	ErrMail = errors.New("viewer: почта не настроена")
	// ErrRatingRestricted — активная санкция «оценки».
	ErrRatingRestricted = errors.New("viewer: оценки ограничены")
)

// LoginBanned — вход запрещён санкцией (только после верного пароля и подтверждения адреса).
type LoginBanned struct {
	Reason string
	Until  time.Time // zero — бессрочно
}

func (LoginBanned) Error() string { return "viewer: вход ограничен" }

// LoginBlocker — активный запрет входа (реализует moderation.Service).
type LoginBlocker interface {
	LoginBlock(ctx context.Context, viewerID int64) (reason string, until time.Time, ok bool, err error)
}

// SanctionCheck — есть ли активная санкция данного типа.
type SanctionCheck interface {
	Has(ctx context.Context, viewerID int64, kind string) (bool, error)
}

// DB — пул или соединение с транзакциями.
type DB interface {
	db.DBTX
	Begin(ctx context.Context) (pgx.Tx, error)
}

// Policy — сроки и лимиты; нули — значения по умолчанию.
type Policy struct {
	SessionTTL   time.Duration // абсолютный срок сессии (30 дней)
	IdleTimeout  time.Duration // простой (7 дней)
	InviteTTL    time.Duration // срок приглашения (7 дней)
	ResetTTL     time.Duration // срок ссылки сброса (1 час)
	Window       time.Duration // окно счётчиков (15 минут)
	IPLimit      int           // попыток входа с адреса за окно (20)
	EmailLimit   int           // неудачных входов на адрес за окно (5)
	FormLimit    int           // регистраций, запросов и применений сброса/подтверждения с адреса за окно (10)
	ResetLimit   int           // писем сброса на адрес за окно (3); сверх — молча не отправляется
	ConfirmTTL   time.Duration // срок ссылки подтверждения email (48 часов)
	ConfirmLimit int           // писем подтверждения на адрес за окно (3); сверх — молча
}

func (p Policy) withDefaults() Policy {
	def := func(v *time.Duration, d time.Duration) {
		if *v <= 0 {
			*v = d
		}
	}
	defi := func(v *int, d int) {
		if *v <= 0 {
			*v = d
		}
	}
	def(&p.SessionTTL, 30*24*time.Hour)
	def(&p.IdleTimeout, 7*24*time.Hour)
	def(&p.InviteTTL, 7*24*time.Hour)
	def(&p.ResetTTL, time.Hour)
	def(&p.ConfirmTTL, 48*time.Hour)
	def(&p.Window, 15*time.Minute)
	defi(&p.IPLimit, 20)
	defi(&p.EmailLimit, 5)
	defi(&p.FormLimit, 10)
	defi(&p.ResetLimit, 3)
	defi(&p.ConfirmLimit, 3)
	return p
}

// Actor — кто выполняет административное действие (для журнала).
type Actor struct {
	ID   int64 // admin_users.id; 0 — CLI
	Name string
	IP   string
}

// Service — use case аккаунтов зрителей.
type Service struct {
	DB DB
	// Mail — отправка писем; nil — писем нет (ссылку приглашения администратор передаёт сам).
	Mail mail.Sender
	// BaseURL — внешний адрес сайта для ссылок в письмах (без завершающего /).
	BaseURL string
	Policy  Policy
	// SyncMail — отправлять письмо в том же вызове (CLI). Иначе — в фоне: время ответа сброса
	// не зависит от того, есть ли адрес.
	SyncMail bool
	// Verify — проверка пароля (nil — auth.VerifyPassword); подменяется в тестах.
	Verify func(password, encoded string) (bool, error)
	Now    func() time.Time
	// LoginBlocker — санкция «вход»; проверка после верного пароля (не раскрывает наличие адреса).
	LoginBlocker LoginBlocker
	// Sanctions — санкции «оценки» и другие проверки по виду.
	Sanctions SanctionCheck
}

// Session — действующая сессия зрителя.
type Session struct {
	ID        int64 // viewer_sessions.id — номер текущей сессии
	UserID    int64
	Email     string
	Nickname  string // пусто — не задан
	Confirmed bool   // email подтверждён (приглашение или ссылка); иначе HLS закрыт
	// RememberProgress / ShowContinue — настройки истории (ADR 0030); в БД по умолчанию true.
	RememberProgress bool
	ShowContinue     bool
}

// Invite — созданное приглашение.
type Invite struct {
	ID   int64
	Link string // одноразовая ссылка; показывается администратору один раз
	Sent bool   // письмо поставлено в отправку
}

var emailRe = regexp.MustCompile(`^[a-z0-9._%+-]{1,64}@[a-z0-9-]{1,63}(\.[a-z0-9-]{1,63})+$`)

// NormalizeEmail — адрес в нижнем регистре без пробелов; ok=false — формат неверен.
func NormalizeEmail(s string) (string, bool) {
	e := strings.ToLower(strings.TrimSpace(s))
	return e, len(e) <= 254 && emailRe.MatchString(e)
}

// Paths — адреса страниц для ссылок в письмах.
const (
	InvitePath  = "/account/invite"
	ResetPath   = "/account/reset"
	ConfirmPath = "/account/confirm"
)

func (s Service) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

func (s Service) verify(pw, enc string) (bool, error) {
	if s.Verify != nil {
		return s.Verify(pw, enc)
	}
	return auth.VerifyPassword(pw, enc)
}

var dummy = sync.OnceValue(func() string {
	b := make([]byte, 24)
	_, _ = rand.Read(b)
	h, err := auth.HashPassword(base64.RawStdEncoding.EncodeToString(b))
	if err != nil {
		panic(err)
	}
	return h
})

func newToken() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

// validToken — формат токена (43 символа base64url) до обращения к БД.
func validToken(t string) bool {
	if len(t) != 43 {
		return false
	}
	_, err := base64.RawURLEncoding.DecodeString(t)
	return err == nil
}

func emailKey(prefix, e string) string {
	h := sha256.Sum256([]byte(e))
	return prefix + base64.RawURLEncoding.EncodeToString(h[:16])
}

func ipKey(prefix, ip string) string {
	k := prefix + ip
	if len(k) > 100 {
		k = k[:100]
	}
	return k
}

func (s Service) reserve(ctx context.Context, key string) (int, error) {
	p := s.Policy.withDefaults()
	n, err := db.New(s.DB).ReserveLoginAttempt(ctx, db.ReserveLoginAttemptParams{Key: key, WindowSecs: p.Window.Seconds()})
	if err != nil {
		return 0, fmt.Errorf("viewer: throttle: %w", err)
	}
	return int(n), nil
}

func (s Service) tx(ctx context.Context, f func(q *db.Queries) error) error {
	t, err := s.DB.Begin(ctx)
	if err != nil {
		return err
	}
	defer t.Rollback(ctx) //nolint:errcheck
	if err := f(db.New(t)); err != nil {
		return err
	}
	return t.Commit(ctx)
}

func ts(t time.Time) pgtype.Timestamptz { return pgtype.Timestamptz{Time: t, Valid: true} }

func checkPassword(pw string) error {
	if n := len([]rune(pw)); n < auth.MinPasswordLen || len(pw) > auth.MaxPasswordLen {
		return ErrPassword
	}
	return nil
}

func audit(ctx context.Context, q *db.Queries, a Actor, action string, objID int64, details map[string]any) error {
	if details == nil {
		details = map[string]any{}
	}
	b, err := json.Marshal(details)
	if err != nil {
		return err
	}
	return q.InsertAdminAudit(ctx, db.InsertAdminAuditParams{ActorID: pgtype.Int8{Int64: a.ID, Valid: a.ID != 0}, Actor: a.Name, Action: action,
		ObjectType: "viewer", ObjectID: pgtype.Int8{Int64: objID, Valid: objID != 0}, Ip: a.IP, Details: b})
}

// send — письмо в фоне (или сразу при SyncMail). Текст письма и адрес в лог не пишутся: ошибка
// отправителя очищается от адресов (ответ SMTP может их содержать; L3 O2, ADR 0028).
func (s Service) send(m mail.Message, kind string) bool {
	if s.Mail == nil {
		return false
	}
	do := func() error {
		ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
		defer cancel()
		return s.Mail.Send(ctx, m)
	}
	if s.SyncMail {
		if err := do(); err != nil {
			slog.Error("viewer mail", "kind", kind, "err", logsafe.Scrub(err.Error()))
			return false
		}
		return true
	}
	go func() {
		if err := do(); err != nil {
			slog.Error("viewer mail", "kind", kind, "err", logsafe.Scrub(err.Error()))
		}
	}()
	return true
}

// CreateInvite — новое приглашение на адрес (прежние неиспользованные отзываются), запись в журнал
// и письмо со ссылкой. Адрес уже зарегистрированного зрителя — ErrExists.
func (s Service) CreateInvite(ctx context.Context, a Actor, email string) (Invite, error) {
	e, ok := NormalizeEmail(email)
	if !ok {
		return Invite{}, ErrEmail
	}
	p := s.Policy.withDefaults()
	tok, err := newToken()
	if err != nil {
		return Invite{}, err
	}
	var id int64
	err = s.tx(ctx, func(q *db.Queries) error {
		if _, err := q.GetViewerByEmail(ctx, e); err == nil {
			return ErrExists
		} else if !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		if _, err := q.RevokeOpenViewerInvites(ctx, e); err != nil {
			return err
		}
		id, err = q.CreateViewerInvite(ctx, db.CreateViewerInviteParams{Email: e, TokenHash: auth.HashToken(tok),
			CreatedBy: pgtype.Int8{Int64: a.ID, Valid: a.ID != 0}, ExpiresAt: ts(s.now().Add(p.InviteTTL))})
		if err != nil {
			return err
		}
		return audit(ctx, q, a, "viewer.invite", 0, map[string]any{"invite": id, "email": e})
	})
	if err != nil {
		return Invite{}, err
	}
	link := s.BaseURL + InvitePath + "?t=" + tok
	sent := s.send(mail.Message{To: e, Subject: "Приглашение на Hentaiplus",
		Text: "Вас пригласили на закрытое тестирование Hentaiplus (18+).\n\nЧтобы создать аккаунт, откройте ссылку:\n" + link +
			"\n\nСсылка одноразовая и действует до " + s.now().Add(p.InviteTTL).UTC().Format("2006-01-02 15:04") + " UTC.\n" +
			"Если вы не ждали этого письма, просто удалите его.\n"}, "invite")
	return Invite{ID: id, Link: link, Sent: sent}, nil
}

// RevokeInvite — отзыв неиспользованного приглашения.
func (s Service) RevokeInvite(ctx context.Context, a Actor, id int64) error {
	return s.tx(ctx, func(q *db.Queries) error {
		e, err := q.RevokeViewerInvite(ctx, id)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		return audit(ctx, q, a, "viewer.invite_revoke", 0, map[string]any{"invite": id, "email": e})
	})
}

// InviteEmail — адрес действующего приглашения (для страницы регистрации).
func (s Service) InviteEmail(ctx context.Context, tok string) (string, error) {
	if !validToken(tok) {
		return "", ErrToken
	}
	r, err := db.New(s.DB).GetViewerInvite(ctx, auth.HashToken(tok))
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && !s.now().Before(r.ExpiresAt.Time)) {
		return "", ErrToken
	}
	if err != nil {
		return "", err
	}
	return r.Email, nil
}

// Register — создание аккаунта по приглашению и вход. Приглашение гасится в той же транзакции
// (повтор и параллельная регистрация по одной ссылке — ErrToken).
func (s Service) Register(ctx context.Context, tok, password, ip string) (string, error) {
	p := s.Policy.withDefaults()
	if n, err := s.reserve(ctx, ipKey("vform:", ip)); err != nil {
		return "", err
	} else if n > p.FormLimit {
		return "", ErrThrottled
	}
	if err := checkPassword(password); err != nil {
		return "", err
	}
	email, err := s.InviteEmail(ctx, tok)
	if err != nil {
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
	err = s.tx(ctx, func(q *db.Queries) error {
		inv, err := q.GetViewerInvite(ctx, auth.HashToken(tok))
		if errors.Is(err, pgx.ErrNoRows) || (err == nil && inv.Email != email) {
			return ErrToken
		}
		if err != nil {
			return err
		}
		uid, err := q.CreateViewerUser(ctx, db.CreateViewerUserParams{Email: inv.Email, PasswordHash: hash, EmailConfirmedAt: ts(s.now())})
		var pe *pgconn.PgError
		if errors.As(err, &pe) && pe.Code == "23505" {
			return ErrToken
		}
		if err != nil {
			return err
		}
		n, err := q.UseViewerInvite(ctx, db.UseViewerInviteParams{ID: inv.ID, UserID: pgtype.Int8{Int64: uid, Valid: true}})
		if err != nil {
			return err
		}
		if n != 1 {
			return ErrToken
		}
		return q.CreateViewerSession(ctx, db.CreateViewerSessionParams{TokenHash: auth.HashToken(stok), UserID: uid, ExpiresAt: ts(s.now().Add(p.SessionTTL)), Device: deviceFrom(ctx)})
	})
	if err != nil {
		var pe *pgconn.PgError
		if errors.As(err, &pe) && (pe.Code == "40001" || pe.Code == "23505") {
			return "", ErrToken
		}
		return "", err
	}
	return stok, nil
}

// Login — вход по адресу и паролю. Неизвестный адрес, неверный пароль, заблокированный
// и неподтверждённый аккаунт дают один ответ (ErrInvalid). Неизвестный адрес проверяется
// о «пустой» хеш (сопоставимое время). Сессию неподтверждённый получает только по ссылке
// из письма (ADR 0018): иначе после открытой регистрации вход с только что заданным
// паролем выдавал бы, занят ли уже подтверждённый адрес.
func (s Service) Login(ctx context.Context, email, password, ip string) (string, error) {
	p := s.Policy.withDefaults()
	ik := ipKey("vip:", ip)
	if n, err := s.reserve(ctx, ik); err != nil {
		return "", err
	} else if n > p.IPLimit {
		return "", ErrThrottled
	}
	e, ok := NormalizeEmail(email)
	if !ok || password == "" || len(password) > auth.MaxPasswordLen {
		_, _ = s.verify(password, dummy())
		return "", ErrInvalid
	}
	ek := emailKey("vem:", e)
	if n, err := s.reserve(ctx, ek); err != nil {
		return "", err
	} else if n > p.EmailLimit {
		_, _ = s.verify(password, dummy())
		return "", ErrInvalid
	}
	q := db.New(s.DB)
	u, err := q.GetViewerByEmail(ctx, e)
	hash := u.PasswordHash
	if err != nil {
		if !errors.Is(err, pgx.ErrNoRows) {
			return "", fmt.Errorf("viewer: user: %w", err)
		}
		hash = dummy()
	}
	match, verr := s.verify(password, hash)
	if err != nil || verr != nil || !match || u.Disabled || !u.EmailConfirmed {
		return "", ErrInvalid
	}
	if s.LoginBlocker != nil {
		reason, until, blocked, berr := s.LoginBlocker.LoginBlock(ctx, u.ID)
		if berr != nil {
			return "", berr
		}
		if blocked {
			return "", LoginBanned{Reason: reason, Until: until}
		}
	}
	tok, err := s.newSession(ctx, q, u.ID)
	if err != nil {
		return "", err
	}
	if err := q.ClearLoginFailures(ctx, ek); err != nil {
		return "", fmt.Errorf("viewer: throttle: %w", err)
	}
	if err := q.RefundLoginAttempt(ctx, ik); err != nil {
		return "", fmt.Errorf("viewer: throttle: %w", err)
	}
	return tok, nil
}

func (s Service) newSession(ctx context.Context, q *db.Queries, uid int64) (string, error) {
	tok, err := newToken()
	if err != nil {
		return "", err
	}
	if err := q.CreateViewerSession(ctx, db.CreateViewerSessionParams{TokenHash: auth.HashToken(tok), UserID: uid,
		ExpiresAt: ts(s.now().Add(s.Policy.withDefaults().SessionTTL)), Device: deviceFrom(ctx)}); err != nil {
		return "", fmt.Errorf("viewer: session: %w", err)
	}
	return tok, nil
}

// Session — проверка токена: не отозван, учётка активна, не истёк абсолютный срок и простой.
func (s Service) Session(ctx context.Context, tok string) (Session, error) {
	if !validToken(tok) {
		return Session{}, ErrNoSession
	}
	p := s.Policy.withDefaults()
	h := auth.HashToken(tok)
	q := db.New(s.DB)
	r, err := q.GetViewerSession(ctx, h)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return Session{}, ErrNoSession
		}
		return Session{}, fmt.Errorf("viewer: session: %w", err)
	}
	now := s.now()
	if !now.Before(r.ExpiresAt.Time) || now.Sub(r.LastSeenAt.Time) >= p.IdleTimeout {
		_ = q.RevokeViewerSession(ctx, h)
		return Session{}, ErrNoSession
	}
	if s.LoginBlocker != nil {
		_, _, blocked, berr := s.LoginBlocker.LoginBlock(ctx, r.UserID)
		if berr != nil {
			return Session{}, berr
		}
		if blocked {
			_ = q.RevokeViewerSession(ctx, h)
			return Session{}, ErrNoSession
		}
	}
	if now.Sub(r.LastSeenAt.Time) >= time.Minute {
		if err := q.TouchViewerSession(ctx, h); err != nil {
			return Session{}, fmt.Errorf("viewer: touch: %w", err)
		}
	}
	return Session{ID: r.ID, UserID: r.UserID, Email: r.Email, Nickname: r.Nickname, Confirmed: r.EmailConfirmed,
		RememberProgress: r.RememberProgress, ShowContinue: r.ShowContinueWatching}, nil
}

// Logout отзывает сессию (идемпотентно).
func (s Service) Logout(ctx context.Context, tok string) error {
	if !validToken(tok) {
		return nil
	}
	return db.New(s.DB).RevokeViewerSession(ctx, auth.HashToken(tok))
}

// RequestReset — письмо со ссылкой сброса, если адрес зарегистрирован и активен. Ответ одинаков
// для любого адреса (nil), кроме превышения лимита с IP; лимит писем на адрес срабатывает молча.
func (s Service) RequestReset(ctx context.Context, email, ip string) error {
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
	if n, err := s.reserve(ctx, emailKey("vrst:", e)); err != nil || n > p.ResetLimit {
		return err
	}
	tok, err := newToken()
	if err != nil {
		return err
	}
	found := false
	err = s.tx(ctx, func(q *db.Queries) error {
		u, err := q.GetViewerByEmail(ctx, e)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		if u.Disabled {
			return nil
		}
		found = true
		if err := q.ExpireViewerResets(ctx, u.ID); err != nil {
			return err
		}
		return q.CreateViewerReset(ctx, db.CreateViewerResetParams{TokenHash: auth.HashToken(tok), UserID: u.ID, ExpiresAt: ts(s.now().Add(p.ResetTTL))})
	})
	if err != nil || !found {
		return err
	}
	s.send(mail.Message{To: e, Subject: "Сброс пароля Hentaiplus",
		Text: "Кто-то (возможно, вы) запросил сброс пароля на Hentaiplus.\n\nЧтобы задать новый пароль, откройте ссылку:\n" +
			s.BaseURL + ResetPath + "?t=" + tok + "\n\nСсылка одноразовая и действует " + fmt.Sprint(int(p.ResetTTL.Minutes())) + " минут.\n" +
			"Если вы ничего не запрашивали, просто удалите письмо — пароль не изменится.\n"}, "reset")
	return nil
}

// CheckReset — действительна ли ссылка сброса (для показа формы).
func (s Service) CheckReset(ctx context.Context, tok string) error {
	if !validToken(tok) {
		return ErrToken
	}
	_, err := db.New(s.DB).CheckViewerReset(ctx, auth.HashToken(tok))
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrToken
	}
	return err
}

// ResetPassword — новый пароль по ссылке; ссылка гасится, все сессии зрителя отзываются.
func (s Service) ResetPassword(ctx context.Context, tok, password, ip string) error {
	p := s.Policy.withDefaults()
	if n, err := s.reserve(ctx, ipKey("vform:", ip)); err != nil {
		return err
	} else if n > p.FormLimit {
		return ErrThrottled
	}
	if err := checkPassword(password); err != nil {
		return err
	}
	if err := s.CheckReset(ctx, tok); err != nil {
		return err
	}
	hash, err := auth.HashPassword(password)
	if err != nil {
		return err
	}
	return s.tx(ctx, func(q *db.Queries) error {
		uid, err := q.UseViewerReset(ctx, auth.HashToken(tok))
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrToken
		}
		if err != nil {
			return err
		}
		u, err := q.GetViewerByID(ctx, uid)
		if err != nil {
			return err
		}
		if u.Disabled {
			return ErrToken
		}
		if _, err := q.SetViewerPassword(ctx, db.SetViewerPasswordParams{ID: uid, PasswordHash: hash}); err != nil {
			return err
		}
		if _, err := q.RevokeViewerSessions(ctx, uid); err != nil {
			return err
		}
		return q.ExpireViewerResets(ctx, uid)
	})
}

// ChangePassword — смена пароля в своей сессии: проверка текущего пароля, все сессии отзываются,
// выдаётся новая (ротация). Возвращает новый токен.
func (s Service) ChangePassword(ctx context.Context, tok, current, next string) (string, error) {
	se, err := s.Session(ctx, tok)
	if err != nil {
		return "", err
	}
	p := s.Policy.withDefaults()
	key := fmt.Sprintf("vchg:%d", se.UserID)
	if n, err := s.reserve(ctx, key); err != nil {
		return "", err
	} else if n > p.EmailLimit {
		return "", ErrThrottled
	}
	if len(current) > auth.MaxPasswordLen {
		return "", ErrInvalid
	}
	if err := checkPassword(next); err != nil {
		return "", err
	}
	q := db.New(s.DB)
	u, err := q.GetViewerByID(ctx, se.UserID)
	if err != nil {
		return "", err
	}
	if ok, err := s.verify(current, u.PasswordHash); err != nil || !ok {
		return "", ErrInvalid
	}
	hash, err := auth.HashPassword(next)
	if err != nil {
		return "", err
	}
	var ntok string
	err = s.tx(ctx, func(q *db.Queries) error {
		if _, err := q.SetViewerPassword(ctx, db.SetViewerPasswordParams{ID: u.ID, PasswordHash: hash}); err != nil {
			return err
		}
		if _, err := q.RevokeViewerSessions(ctx, u.ID); err != nil {
			return err
		}
		if err := q.ExpireViewerResets(ctx, u.ID); err != nil {
			return err
		}
		ntok, err = s.newSession(ctx, q, u.ID)
		return err
	})
	if err != nil {
		return "", err
	}
	_ = q.ClearLoginFailures(ctx, key)
	return ntok, nil
}

// Invites — последние приглашения (админка).
func (s Service) Invites(ctx context.Context) ([]db.ListViewerInvitesRow, error) {
	return db.New(s.DB).ListViewerInvites(ctx)
}

// Viewers — зрители (админка).
func (s Service) Viewers(ctx context.Context) ([]db.ListViewersRow, error) {
	return db.New(s.DB).ListViewers(ctx)
}

// SetDisabled — блокировка (с отзывом всех сессий) или разблокировка зрителя.
func (s Service) SetDisabled(ctx context.Context, a Actor, id int64, disabled bool) error {
	return s.tx(ctx, func(q *db.Queries) error {
		n, err := q.SetViewerDisabled(ctx, db.SetViewerDisabledParams{ID: id, Disabled: disabled})
		if err != nil {
			return err
		}
		if n == 0 {
			return ErrNotFound
		}
		action := "viewer.enable"
		if disabled {
			action = "viewer.disable"
			if _, err := q.RevokeViewerSessions(ctx, id); err != nil {
				return err
			}
		}
		return audit(ctx, q, a, action, id, nil)
	})
}

// RevokeSessions — отзыв всех сессий зрителя администратором.
func (s Service) RevokeSessions(ctx context.Context, a Actor, id int64) (int64, error) {
	var n int64
	err := s.tx(ctx, func(q *db.Queries) error {
		if _, err := q.GetViewerByID(ctx, id); errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		} else if err != nil {
			return err
		}
		var err error
		if n, err = q.RevokeViewerSessions(ctx, id); err != nil {
			return err
		}
		return audit(ctx, q, a, "viewer.sessions_revoke", id, map[string]any{"sessions": n})
	})
	return n, err
}
