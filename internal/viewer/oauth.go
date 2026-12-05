package viewer

import (
	"context"
	"crypto/subtle"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"

	"goanime/internal/auth"
	"goanime/internal/db"
	"goanime/internal/oauth"
)

// Вход через Google, Яндекс ID и VK ID (ADR 0090). Правила:
//   - state одноразовый (DELETE … RETURNING), 10 минут, привязан к cookie браузера (binding) и провайдеру;
//   - никакой автоматической привязки по адресу: адрес уже занят — отказ с подсказкой привязать из настроек;
//   - привязка — только из своей сессии (та же сессия на возврате) после повторного подтверждения;
//   - новый аккаунт — по приглашению (адрес приглашения) или при open_registration, после согласия 18+;
//   - санкция входа и блокировка действуют; у персонала (admin_users) входа через провайдеров нет.

var (
	// ErrOAuthState — state неизвестен, использован, истёк, от другого браузера или провайдера.
	ErrOAuthState = errors.New("viewer: oauth state недействителен")
	// ErrOAuthInviteOnly — регистрация только по приглашению.
	ErrOAuthInviteOnly = errors.New("viewer: регистрация только по приглашению")
	// ErrOAuthNoEmail — провайдер не передал адрес.
	ErrOAuthNoEmail = errors.New("viewer: провайдер не передал адрес")
	// ErrOAuthEmailExists — аккаунт с этим адресом уже есть (автопривязки нет).
	ErrOAuthEmailExists = errors.New("viewer: адрес уже зарегистрирован")
	// ErrOAuthTaken — внешний аккаунт уже привязан к другому зрителю.
	ErrOAuthTaken = errors.New("viewer: внешний аккаунт привязан к другому профилю")
	// ErrOAuthHasProvider — у зрителя уже привязан аккаунт этого провайдера.
	ErrOAuthHasProvider = errors.New("viewer: провайдер уже привязан")
	// ErrOAuthLastMethod — отвязка оставила бы аккаунт без способа входа.
	ErrOAuthLastMethod = errors.New("viewer: последний способ входа")
	// ErrReauthStale — у аккаунта без пароля вход через провайдера был больше FreshLogin назад.
	ErrReauthStale = errors.New("viewer: нужен повторный вход")
)

const (
	// OAuthStateTTL — срок state; OAuthPendingTTL — срок незавершённой регистрации.
	OAuthStateTTL   = 10 * time.Minute
	OAuthPendingTTL = 15 * time.Minute
	// FreshLogin — для аккаунта без пароля повторное подтверждение = вход через провайдера не раньше.
	FreshLogin   = 10 * time.Minute
	PurposeLogin = "login"
	PurposeLink  = "link"
)

// OAuthBegin — запрошенный вход/привязка: значения для адреса авторизации и cookie привязки.
type OAuthBegin struct {
	State, Verifier, Nonce string
	Binding                string // значение cookie браузера (в БД — только sha256)
}

// OAuthState — погашенный state.
type OAuthState struct {
	Provider    oauth.Provider
	Purpose     string
	UserID      int64
	SessionHash []byte
	Verifier    string
	Nonce       string
	Next        string
	InviteHash  []byte
}

// OAuthOutcome — итог возврата от провайдера.
type OAuthOutcome struct {
	Kind    string // "login", "signup", "linked"
	Session string // новый токен сессии (login)
	Pending string // токен незавершённой регистрации (signup)
	Next    string
}

// OAuthPending — незавершённая регистрация (страница согласия 18+).
type OAuthPending struct {
	Provider oauth.Provider
	Email    string
	Invite   bool
	Verified bool // адрес подтверждён провайдером или приглашением
}

// OAuthLinked — привязанный внешний аккаунт.
type OAuthLinked struct {
	Provider  oauth.Provider
	Email     string
	Since     time.Time
	LastLogin time.Time
}

func (s Service) audSelf(ctx context.Context, q *db.Queries, action string, uid int64, p oauth.Provider) error {
	return audit(ctx, q, Actor{Name: ActorSelf}, action, uid, map[string]any{"provider": string(p)})
}

// OAuthStart — новый state. Для привязки нужна действующая сессия (sessionTok), владелец — из неё.
// inviteTok — приглашение из cookie ссылки (новый аккаунт получит адрес приглашения).
func (s Service) OAuthStart(ctx context.Context, p oauth.Provider, purpose, sessionTok, next, inviteTok string) (OAuthBegin, error) {
	if !oauth.Valid(string(p)) || (purpose != PurposeLogin && purpose != PurposeLink) || len(next) > 512 {
		return OAuthBegin{}, ErrOAuthState
	}
	var b OAuthBegin
	for _, v := range []*string{&b.State, &b.Verifier, &b.Nonce, &b.Binding} {
		r, err := oauth.Random()
		if err != nil {
			return OAuthBegin{}, err
		}
		*v = r
	}
	arg := db.CreateOAuthStateParams{StateHash: auth.HashToken(b.State), BindingHash: auth.HashToken(b.Binding), Provider: string(p),
		Purpose: purpose, CodeVerifier: b.Verifier, Nonce: b.Nonce, Next: next, ExpiresAt: ts(s.now().Add(OAuthStateTTL))}
	if purpose == PurposeLink {
		se, err := s.Session(ctx, sessionTok)
		if err != nil {
			return OAuthBegin{}, err
		}
		arg.UserID = pgtype.Int8{Int64: se.UserID, Valid: true}
		arg.SessionHash = auth.HashToken(sessionTok)
	} else if validToken(inviteTok) {
		arg.InviteHash = auth.HashToken(inviteTok)
	}
	q := db.New(s.DB)
	_ = q.DeleteExpiredOAuthStates(ctx)
	if err := q.CreateOAuthState(ctx, arg); err != nil {
		return OAuthBegin{}, fmt.Errorf("viewer: oauth state: %w", err)
	}
	return b, nil
}

// OAuthConsume — гасит state (в любом исходе) и проверяет привязку к браузеру, провайдера (mix-up) и срок.
func (s Service) OAuthConsume(ctx context.Context, p oauth.Provider, state, binding string) (OAuthState, error) {
	if !validToken(state) || !validToken(binding) {
		return OAuthState{}, ErrOAuthState
	}
	r, err := db.New(s.DB).ConsumeOAuthState(ctx, auth.HashToken(state))
	if errors.Is(err, pgx.ErrNoRows) {
		return OAuthState{}, ErrOAuthState
	}
	if err != nil {
		return OAuthState{}, err
	}
	if subtle.ConstantTimeCompare(r.BindingHash, auth.HashToken(binding)) != 1 || r.Provider != string(p) || !s.now().Before(r.ExpiresAt.Time) {
		return OAuthState{}, ErrOAuthState
	}
	return OAuthState{Provider: p, Purpose: r.Purpose, UserID: r.UserID.Int64, SessionHash: r.SessionHash, Verifier: r.CodeVerifier,
		Nonce: r.Nonce, Next: r.Next, InviteHash: r.InviteHash}, nil
}

// OAuthFinish — проверенный внешний аккаунт после обмена кода: вход, привязка или начало регистрации.
func (s Service) OAuthFinish(ctx context.Context, st OAuthState, id oauth.Identity, sessionTok string, openReg bool) (OAuthOutcome, error) {
	if id.Provider != st.Provider || id.Subject == "" {
		return OAuthOutcome{}, ErrOAuthState
	}
	q := db.New(s.DB)
	if st.Purpose == PurposeLink {
		return s.oauthLink(ctx, st, id, sessionTok)
	}
	ident, err := q.GetOAuthIdentity(ctx, db.GetOAuthIdentityParams{Provider: string(id.Provider), Subject: id.Subject})
	switch {
	case err == nil:
		if ident.Disabled {
			return OAuthOutcome{}, ErrInvalid
		}
		if s.LoginBlocker != nil {
			reason, until, blocked, berr := s.LoginBlocker.LoginBlock(ctx, ident.UserID)
			if berr != nil {
				return OAuthOutcome{}, berr
			}
			if blocked {
				return OAuthOutcome{}, LoginBanned{Reason: reason, Until: until}
			}
		}
		tok, err := s.newSession(ctx, q, ident.UserID)
		if err != nil {
			return OAuthOutcome{}, err
		}
		_ = q.TouchOAuthIdentity(ctx, ident.ID)
		return OAuthOutcome{Kind: "login", Session: tok, Next: st.Next}, nil
	case !errors.Is(err, pgx.ErrNoRows):
		return OAuthOutcome{}, err
	}
	// Новый аккаунт.
	email, verified := "", id.EmailVerified
	if st.InviteHash != nil {
		if inv, err := q.GetViewerInvite(ctx, st.InviteHash); err == nil && s.now().Before(inv.ExpiresAt.Time) {
			email, verified = inv.Email, true
		}
	}
	if email == "" {
		if !openReg {
			return OAuthOutcome{}, ErrOAuthInviteOnly
		}
		e, ok := NormalizeEmail(id.Email)
		if !ok {
			return OAuthOutcome{}, ErrOAuthNoEmail
		}
		email = e
	}
	if _, err := q.GetViewerByEmail(ctx, email); err == nil {
		return OAuthOutcome{}, ErrOAuthEmailExists
	} else if !errors.Is(err, pgx.ErrNoRows) {
		return OAuthOutcome{}, err
	}
	ptok, err := newToken()
	if err != nil {
		return OAuthOutcome{}, err
	}
	_ = q.DeleteExpiredOAuthPending(ctx)
	if err := q.CreateOAuthPending(ctx, db.CreateOAuthPendingParams{TokenHash: auth.HashToken(ptok), Provider: string(id.Provider), Subject: id.Subject,
		Email: email, EmailVerified: verified, InviteHash: st.InviteHash, Next: st.Next, ExpiresAt: ts(s.now().Add(OAuthPendingTTL))}); err != nil {
		return OAuthOutcome{}, err
	}
	return OAuthOutcome{Kind: "signup", Pending: ptok, Next: st.Next}, nil
}

func (s Service) oauthLink(ctx context.Context, st OAuthState, id oauth.Identity, sessionTok string) (OAuthOutcome, error) {
	se, err := s.Session(ctx, sessionTok)
	if err != nil {
		return OAuthOutcome{}, err
	}
	// Возврат в той же сессии, что начала привязку (иначе чужая вкладка/сессия привязала бы свой аккаунт).
	if se.UserID != st.UserID || subtle.ConstantTimeCompare(st.SessionHash, auth.HashToken(sessionTok)) != 1 {
		return OAuthOutcome{}, ErrOAuthState
	}
	err = s.tx(ctx, func(q *db.Queries) error {
		if other, err := q.GetOAuthIdentity(ctx, db.GetOAuthIdentityParams{Provider: string(id.Provider), Subject: id.Subject}); err == nil {
			if other.UserID == se.UserID {
				return ErrOAuthHasProvider
			}
			return ErrOAuthTaken
		} else if !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		em := pgtype.Text{}
		if e, ok := NormalizeEmail(id.Email); ok {
			em = pgtype.Text{String: e, Valid: true}
		}
		if _, err := q.CreateOAuthIdentity(ctx, db.CreateOAuthIdentityParams{UserID: se.UserID, Provider: string(id.Provider), Subject: id.Subject, Email: em}); err != nil {
			var pe *pgconn.PgError
			if errors.As(err, &pe) && pe.Code == "23505" {
				return ErrOAuthHasProvider
			}
			return err
		}
		return s.audSelf(ctx, q, "viewer.oauth_link", se.UserID, id.Provider)
	})
	if err != nil {
		return OAuthOutcome{}, err
	}
	return OAuthOutcome{Kind: "linked", Next: "/account"}, nil
}

// OAuthPendingInfo — данные незавершённой регистрации для страницы согласия.
func (s Service) OAuthPendingInfo(ctx context.Context, tok string) (OAuthPending, error) {
	if !validToken(tok) {
		return OAuthPending{}, ErrToken
	}
	r, err := db.New(s.DB).GetOAuthPending(ctx, auth.HashToken(tok))
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && !s.now().Before(r.ExpiresAt.Time)) {
		return OAuthPending{}, ErrToken
	}
	if err != nil {
		return OAuthPending{}, err
	}
	return OAuthPending{Provider: oauth.Provider(r.Provider), Email: r.Email, Invite: r.InviteHash != nil, Verified: r.EmailVerified}, nil
}

// OAuthSignup — создание аккаунта после согласия 18+: пароль не задан (случайный хеш, вход по паролю
// закрыт), адрес подтверждён, если его подтвердил провайдер или приглашение. Возвращает токен сессии и next.
func (s Service) OAuthSignup(ctx context.Context, tok, ip string) (string, string, error) {
	p := s.Policy.withDefaults()
	if n, err := s.reserve(ctx, ipKey("vform:", ip)); err != nil {
		return "", "", err
	} else if n > p.FormLimit {
		return "", "", ErrThrottled
	}
	if !validToken(tok) {
		return "", "", ErrToken
	}
	rnd, err := newToken()
	if err != nil {
		return "", "", err
	}
	hash, err := auth.HashPassword(rnd)
	if err != nil {
		return "", "", err
	}
	stok, err := newToken()
	if err != nil {
		return "", "", err
	}
	var next string
	var confirmed bool
	err = s.tx(ctx, func(q *db.Queries) error {
		r, err := q.ConsumeOAuthPending(ctx, auth.HashToken(tok))
		if errors.Is(err, pgx.ErrNoRows) || (err == nil && !s.now().Before(r.ExpiresAt.Time)) {
			return ErrToken
		}
		if err != nil {
			return err
		}
		next, confirmed = r.Next, r.EmailVerified
		var invID int64
		if r.InviteHash != nil {
			inv, err := q.GetViewerInvite(ctx, r.InviteHash)
			if err != nil || inv.Email != r.Email || !s.now().Before(inv.ExpiresAt.Time) {
				return ErrToken
			}
			invID = inv.ID
		}
		ca := pgtype.Timestamptz{}
		if confirmed {
			ca = ts(s.now())
		}
		uid, err := q.CreateViewerUserOAuth(ctx, db.CreateViewerUserOAuthParams{Email: r.Email, PasswordHash: hash, EmailConfirmedAt: ca})
		var pe *pgconn.PgError
		if errors.As(err, &pe) && pe.Code == "23505" {
			return ErrOAuthEmailExists
		}
		if err != nil {
			return err
		}
		if _, err := q.CreateOAuthIdentity(ctx, db.CreateOAuthIdentityParams{UserID: uid, Provider: r.Provider, Subject: r.Subject,
			Email: pgtype.Text{String: r.Email, Valid: true}}); err != nil {
			if errors.As(err, &pe) && pe.Code == "23505" {
				return ErrOAuthTaken
			}
			return err
		}
		if invID != 0 {
			n, err := q.UseViewerInvite(ctx, db.UseViewerInviteParams{ID: invID, UserID: pgtype.Int8{Int64: uid, Valid: true}})
			if err != nil {
				return err
			}
			if n != 1 {
				return ErrToken
			}
		}
		if err := q.CreateViewerSession(ctx, db.CreateViewerSessionParams{TokenHash: auth.HashToken(stok), UserID: uid, ExpiresAt: ts(s.now().Add(p.SessionTTL)), Device: deviceFrom(ctx)}); err != nil {
			return err
		}
		rememberLocale(ctx, q, uid)
		return s.audSelf(ctx, q, "viewer.oauth_signup", uid, oauth.Provider(r.Provider))
	})
	if err != nil {
		var pe *pgconn.PgError
		if errors.As(err, &pe) && pe.Code == "40001" {
			return "", "", ErrToken
		}
		return "", "", err
	}
	if !confirmed {
		// Адрес не подтверждён провайдером (VK ID): письмо со ссылкой, как при открытой регистрации.
		_ = s.RequestConfirmSession(ctx, stok)
	}
	return stok, next, nil
}

// OAuthIdentities — привязанные аккаунты и задан ли пароль (владелец — из сессии).
func (s Service) OAuthIdentities(ctx context.Context, tok string) ([]OAuthLinked, bool, error) {
	se, err := s.Session(ctx, tok)
	if err != nil {
		return nil, true, err
	}
	q := db.New(s.DB)
	u, err := q.GetViewerByID(ctx, se.UserID)
	if err != nil {
		return nil, true, err
	}
	rows, err := q.ListOAuthIdentities(ctx, se.UserID)
	if err != nil {
		return nil, true, err
	}
	out := make([]OAuthLinked, 0, len(rows))
	for _, r := range rows {
		out = append(out, OAuthLinked{Provider: oauth.Provider(r.Provider), Email: r.Email, Since: r.CreatedAt.Time, LastLogin: r.LastLoginAt.Time})
	}
	return out, u.PasswordSet, nil
}

// OAuthReauth — повторное подтверждение перед привязкой/отвязкой (как перед выгрузкой и удалением).
func (s Service) OAuthReauth(ctx context.Context, tok, password string) error {
	_, err := s.reauth(ctx, tok, password)
	return err
}

// OAuthUnlink — отвязка провайдера; должен остаться пароль или другой привязанный аккаунт.
func (s Service) OAuthUnlink(ctx context.Context, tok, password string, p oauth.Provider) error {
	se, err := s.reauth(ctx, tok, password)
	if err != nil {
		return err
	}
	return s.tx(ctx, func(q *db.Queries) error {
		u, err := q.GetViewerByID(ctx, se.UserID)
		if err != nil {
			return err
		}
		n, err := q.CountOAuthIdentities(ctx, se.UserID)
		if err != nil {
			return err
		}
		if !u.PasswordSet && n <= 1 {
			return ErrOAuthLastMethod
		}
		d, err := q.DeleteOAuthIdentity(ctx, db.DeleteOAuthIdentityParams{UserID: se.UserID, Provider: string(p)})
		if err != nil {
			return err
		}
		if d == 0 {
			return ErrNotFound
		}
		return s.audSelf(ctx, q, "viewer.oauth_unlink", se.UserID, p)
	})
}
