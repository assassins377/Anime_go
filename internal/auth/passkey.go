package auth

// Ключи доступа (WebAuthn/passkey) администратора: второй фактор наравне с TOTP (ADR 0023)
// и вход вместо пароля с последующим TOTP (ADR 0062).
// Криптография и разбор ответов — библиотека github.com/go-webauthn/webauthn; здесь — привязка
// вызовов к сессии, одноразовость, владение ключами, счётчики, журнал и лимиты.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/url"
	"strings"
	"time"

	"github.com/go-webauthn/webauthn/protocol"
	"github.com/go-webauthn/webauthn/webauthn"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"

	"goanime/internal/db"
)

const (
	// PasskeyMax — ключей на учётку.
	PasskeyMax = 10
	// PasskeyBodyMax — предел ответа браузера (JSON) на регистрацию и вход.
	PasskeyBodyMax = 64 << 10
	// ChallengeTTL — срок одноразового вызова.
	ChallengeTTL = 3 * time.Minute

	purposeLogin    = "login"
	purposeRegister = "register"
	purposeDiscover = "discover"
)

var (
	// ErrNoPasskey — у учётки нет ключей (вход по ключу недоступен).
	ErrNoPasskey = errors.New("auth: ключей доступа нет")
	// ErrPasskeyLimit — достигнут предел ключей.
	ErrPasskeyLimit = errors.New("auth: слишком много ключей доступа")
	// ErrPasskeyName — пустое или длинное название ключа.
	ErrPasskeyName = errors.New("auth: название ключа: 1–64 символа")
	// ErrNotFound — ключ не найден у этой учётки.
	ErrNotFound = errors.New("auth: не найдено")
	// ErrEnrollCodeRequired — APP_ADMIN_PASSKEY_REQUIRED: первый ключ — только по коду регистрации
	// из bin/admin passkey-enroll (ADR 0027); из сессии, повышенной кодом, ключ не добавляется.
	ErrEnrollCodeRequired = errors.New("auth: первый ключ — по коду регистрации")
	// ErrLastPasskey — APP_ADMIN_PASSKEY_REQUIRED: последний ключ не удаляется из админки (иначе учётка
	// вернулась бы к входу по коду); утеря всех ключей — bin/admin passkey-reset.
	ErrLastPasskey = errors.New("auth: последний ключ доступа")
)

// PasskeyConfig — RP ID и точный список допустимых Origin (APP_WEBAUTHN_RP_ID, APP_WEBAUTHN_ORIGINS).
type PasskeyConfig struct {
	RPID    string
	Origins []string
	Name    string // отображаемое имя RP
	Dev     bool   // APP_ENV=dev: разрешён http://localhost
}

// Validate — строгие правила (ADR 0023): RP ID — доменное имя без схемы, порта и пути (не IP);
// каждый Origin — ровно схема://хост[:порт], хост равен RP ID или его поддомен; https обязателен,
// http — только для localhost в dev (исключение WebAuthn для «потенциально доверенного» происхождения).
func (c PasskeyConfig) Validate() error {
	id := c.RPID
	if id == "" || id != strings.ToLower(id) || strings.ContainsAny(id, ":/ @?#") || net.ParseIP(id) != nil || strings.HasPrefix(id, ".") || strings.HasSuffix(id, ".") {
		return fmt.Errorf("webauthn: RP ID — доменное имя в нижнем регистре без схемы и порта")
	}
	if id == "localhost" && !c.Dev {
		return fmt.Errorf("webauthn: RP ID localhost — только APP_ENV=dev")
	}
	if len(c.Origins) == 0 || len(c.Origins) > 5 {
		return fmt.Errorf("webauthn: нужен от 1 до 5 Origin")
	}
	for _, o := range c.Origins {
		u, err := url.Parse(o)
		if err != nil || u.Host == "" || u.User != nil || (u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.Fragment != "" || strings.HasSuffix(o, "/") {
			return fmt.Errorf("webauthn: Origin %q: ожидается схема://хост[:порт]", o)
		}
		h := u.Hostname()
		if h != strings.ToLower(h) || (h != id && !strings.HasSuffix(h, "."+id)) {
			return fmt.Errorf("webauthn: Origin %q не относится к RP ID", o)
		}
		switch {
		case u.Scheme == "https":
		case u.Scheme == "http" && c.Dev && h == "localhost":
		default:
			return fmt.Errorf("webauthn: Origin %q: только https (http — localhost в dev)", o)
		}
	}
	return nil
}

// TxDB — пул с транзакциями (*pgxpool.Pool).
type TxDB interface {
	db.DBTX
	Begin(ctx context.Context) (pgx.Tx, error)
}

// Passkeys — регистрация, вход и управление ключами. Session/Reauth/лимиты — из Auth.
type Passkeys struct {
	Auth Service
	DB   TxDB
	wa   *webauthn.WebAuthn
}

// NewPasskeys проверяет конфигурацию; ошибка — приложение не стартует.
func NewPasskeys(a Service, pool TxDB, c PasskeyConfig) (*Passkeys, error) {
	if err := c.Validate(); err != nil {
		return nil, err
	}
	if c.Name == "" {
		c.Name = "Hentaiplus admin"
	}
	t := webauthn.TimeoutConfig{Enforce: true, Timeout: ChallengeTTL, TimeoutUVD: ChallengeTTL}
	wa, err := webauthn.New(&webauthn.Config{RPID: c.RPID, RPDisplayName: c.Name, RPOrigins: c.Origins,
		AttestationPreference: protocol.PreferNoAttestation,
		AuthenticatorSelection: protocol.AuthenticatorSelection{ResidentKey: protocol.ResidentKeyRequirementRequired,
			UserVerification: protocol.VerificationRequired},
		Timeouts: webauthn.TimeoutsConfig{Login: t, Registration: t}})
	if err != nil {
		return nil, fmt.Errorf("webauthn: %w", err)
	}
	return &Passkeys{Auth: a, DB: pool, wa: wa}, nil
}

// Passkey — ключ для списка (без ключевого материала).
type Passkey struct {
	ID       int64
	Name     string
	Synced   bool // backup_state: копия в облаке поставщика (passkey)
	Created  time.Time
	LastUsed time.Time
}

// Actor — кто действует (для журнала): адрес из доверенного ClientIP.
type Actor struct {
	IP string
}

type waUser struct {
	id     int64
	name   string
	handle []byte
	creds  []webauthn.Credential
	rows   []db.ListAdminPasskeysRow
}

func (u *waUser) WebAuthnID() []byte                         { return u.handle }
func (u *waUser) WebAuthnName() string                       { return u.name }
func (u *waUser) WebAuthnDisplayName() string                { return u.name }
func (u *waUser) WebAuthnCredentials() []webauthn.Credential { return u.creds }

func (p *Passkeys) user(ctx context.Context, q *db.Queries, uid int64) (*waUser, error) {
	r, err := q.AdminWebAuthnUser(ctx, uid)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrNoSession
		}
		return nil, err
	}
	rows, err := q.ListAdminPasskeys(ctx, uid)
	if err != nil {
		return nil, err
	}
	u := &waUser{id: r.ID, name: r.Username, handle: r.WebauthnHandle, rows: rows}
	for _, k := range rows {
		var tr []protocol.AuthenticatorTransport
		for _, t := range strings.Split(k.Transports, ",") {
			if t != "" {
				tr = append(tr, protocol.AuthenticatorTransport(t))
			}
		}
		u.creds = append(u.creds, webauthn.Credential{ID: k.CredentialID, PublicKey: k.PublicKey, AttestationFormat: k.AttestationFmt,
			Transport: tr, Flags: webauthn.CredentialFlags{UserPresent: true, UserVerified: true, BackupEligible: k.BackupEligible, BackupState: k.BackupState},
			Authenticator: webauthn.Authenticator{AAGUID: k.Aaguid, SignCount: uint32(k.SignCount)}})
	}
	return u, nil
}

func (p *Passkeys) putChallenge(ctx context.Context, q *db.Queries, se Session, purpose string, sd *webauthn.SessionData) error {
	b, err := json.Marshal(sd)
	if err != nil {
		return err
	}
	now := p.Auth.now()
	_ = q.PurgeWebAuthnChallenges(ctx, pgtype.Timestamptz{Time: now, Valid: true})
	return q.PutWebAuthnChallenge(ctx, db.PutWebAuthnChallengeParams{SessionHash: se.hash, Purpose: purpose, UserID: pgtype.Int8{Int64: se.UserID, Valid: true}, Data: b,
		ExpiresAt: pgtype.Timestamptz{Time: now.Add(ChallengeTTL), Valid: true}})
}

// takeChallenge — атомарное одноразовое потребление вызова этой сессии и назначения; чужая учётка,
// истёкший, повторный — ErrInvalid.
func (p *Passkeys) takeChallenge(ctx context.Context, q *db.Queries, se Session, purpose string) (webauthn.SessionData, error) {
	var sd webauthn.SessionData
	r, err := q.TakeWebAuthnChallenge(ctx, db.TakeWebAuthnChallengeParams{SessionHash: se.hash, Purpose: purpose})
	if errors.Is(err, pgx.ErrNoRows) {
		return sd, ErrInvalid
	}
	if err != nil {
		return sd, err
	}
	if !r.UserID.Valid || r.UserID.Int64 != se.UserID || !r.ExpiresAt.Valid || !p.Auth.now().Before(r.ExpiresAt.Time) {
		return sd, ErrInvalid
	}
	if err := json.Unmarshal(r.Data, &sd); err != nil || sd.Challenge == "" || sd.UserVerification != protocol.VerificationRequired {
		return sd, ErrInvalid
	}
	return sd, nil
}

// Has — есть ли у учётки сессии ключи (для страницы второго фактора).
func (p *Passkeys) Has(ctx context.Context, tok string) bool {
	se, err := p.Auth.Session(ctx, tok)
	if err != nil {
		return false
	}
	n, err := db.New(p.DB).CountAdminPasskeys(ctx, se.UserID)
	return err == nil && n > 0
}

// LoginOptions — параметры navigator.credentials.get для сессии после пароля (ещё без второго фактора).
// Только при включённом TOTP (резерв не отключается) и при наличии ключей.
func (p *Passkeys) LoginOptions(ctx context.Context, tok string) ([]byte, error) {
	se, err := p.Auth.Session(ctx, tok)
	if err != nil {
		return nil, err
	}
	if se.MFA || !se.HasTOTP {
		return nil, ErrMFAState
	}
	q := db.New(p.DB)
	u, err := p.user(ctx, q, se.UserID)
	if err != nil {
		return nil, err
	}
	if len(u.creds) == 0 {
		return nil, ErrNoPasskey
	}
	opts, sd, err := p.wa.BeginLogin(u, webauthn.WithUserVerification(protocol.VerificationRequired))
	if err != nil {
		return nil, fmt.Errorf("webauthn: begin login: %w", err)
	}
	if err := p.putChallenge(ctx, q, se, purposeLogin, sd); err != nil {
		return nil, err
	}
	return json.Marshal(opts)
}

// Login проверяет ответ ключа и повышает сессию (ротация токена, как после TOTP). Любая ошибка
// разбора, подписи, Origin, RP ID, UV, владения, счётчика или вызова — ErrInvalid и учёт в общем
// лимите второго фактора (превышение — ErrThrottled и отзыв сессии). Сессия не выдаётся.
func (p *Passkeys) Login(ctx context.Context, tok string, body []byte) (string, error) {
	se, err := p.Auth.Session(ctx, tok)
	if err != nil {
		return "", err
	}
	if se.MFA || !se.HasTOTP {
		return "", ErrMFAState
	}
	if err := p.Auth.mfaGuard(ctx, se); err != nil {
		return "", err
	}
	q := db.New(p.DB)
	sd, err := p.takeChallenge(ctx, q, se, purposeLogin)
	if err != nil {
		return "", err
	}
	if len(body) == 0 || len(body) > PasskeyBodyMax {
		return "", ErrInvalid
	}
	parsed, err := protocol.ParseCredentialRequestResponseBytes(body)
	if err != nil {
		return "", ErrInvalid
	}
	u, err := p.user(ctx, q, se.UserID)
	if err != nil {
		return "", err
	}
	cred, err := p.wa.ValidateLogin(u, sd, parsed)
	if err != nil || cred.Authenticator.CloneWarning || !parsed.Response.AuthenticatorData.Flags.HasUserVerified() {
		return "", ErrInvalid
	}
	var row *db.ListAdminPasskeysRow
	for i := range u.rows {
		if bytes.Equal(u.rows[i].CredentialID, cred.ID) {
			row = &u.rows[i]
		}
	}
	if row == nil {
		return "", ErrInvalid
	}
	n, err := q.UseAdminPasskey(ctx, db.UseAdminPasskeyParams{NewCount: int64(cred.Authenticator.SignCount), BackupState: cred.Flags.BackupState,
		ID: row.ID, UserID: se.UserID, OldCount: row.SignCount})
	if err != nil {
		return "", err
	}
	if n != 1 {
		return "", ErrInvalid
	}
	ntok, err := p.Auth.elevate(ctx, se, MethodPasskey)
	if err != nil {
		return "", err
	}
	_ = p.Auth.Q.ClearLoginFailures(ctx, mfaKey(se.UserID))
	return ntok, nil
}

// RegisterOptions — параметры navigator.credentials.create. Только повышенная сессия и свежий код
// TOTP (Reauth: тот же лимит и защита от повтора); не больше PasskeyMax ключей.
func (p *Passkeys) RegisterOptions(ctx context.Context, tok, code string) ([]byte, error) {
	// До повторного кода: отказ не расходует код и попытку.
	if err := p.requireKey(ctx, tok, 1, ErrEnrollCodeRequired); err != nil {
		return nil, err
	}
	if err := p.Auth.Reauth(ctx, tok, code); err != nil {
		return nil, err
	}
	se, err := p.Auth.Session(ctx, tok)
	if err != nil {
		return nil, err
	}
	q := db.New(p.DB)
	u, err := p.user(ctx, q, se.UserID)
	if err != nil {
		return nil, err
	}
	if len(u.creds) >= PasskeyMax {
		return nil, ErrPasskeyLimit
	}
	excl := make([]protocol.CredentialDescriptor, 0, len(u.creds))
	for _, c := range u.creds {
		excl = append(excl, c.Descriptor())
	}
	opts, sd, err := p.wa.BeginRegistration(u, webauthn.WithExclusions(excl))
	if err != nil {
		return nil, fmt.Errorf("webauthn: begin registration: %w", err)
	}
	if err := p.putChallenge(ctx, q, se, purposeRegister, sd); err != nil {
		return nil, err
	}
	return json.Marshal(opts)
}

// Register проверяет ответ и сохраняет ключ; запись в журнал — в той же транзакции (без названия
// и идентификатора ключа). Ошибка проверки — ErrInvalid.
func (p *Passkeys) Register(ctx context.Context, tok, name string, body []byte, a Actor) (int64, error) {
	name = strings.TrimSpace(name)
	if name == "" || len([]rune(name)) > 64 {
		return 0, ErrPasskeyName
	}
	se, err := p.Auth.Session(ctx, tok)
	if err != nil {
		return 0, err
	}
	if !se.MFA {
		return 0, ErrMFAState
	}
	q := db.New(p.DB)
	sd, err := p.takeChallenge(ctx, q, se, purposeRegister)
	if err != nil {
		return 0, err
	}
	if len(body) == 0 || len(body) > PasskeyBodyMax {
		return 0, ErrInvalid
	}
	parsed, err := protocol.ParseCredentialCreationResponseBytes(body)
	if err != nil {
		return 0, ErrInvalid
	}
	u, err := p.user(ctx, q, se.UserID)
	if err != nil {
		return 0, err
	}
	cred, err := p.wa.CreateCredential(u, sd, parsed)
	if err != nil || !cred.Flags.UserVerified || !cred.Flags.UserPresent {
		return 0, ErrInvalid
	}
	in := credentialParams(se.UserID, cred, name)
	var id int64
	err = p.tx(ctx, func(q *db.Queries) error {
		n, err := q.CountAdminPasskeys(ctx, se.UserID)
		if err != nil {
			return err
		}
		if n >= PasskeyMax {
			return ErrPasskeyLimit
		}
		if id, err = q.InsertAdminPasskey(ctx, in); err != nil {
			var pe *pgconn.PgError
			if errors.As(err, &pe) && (pe.Code == "23505" || pe.Code == "23514") {
				return ErrInvalid // ключ уже зарегистрирован (в том числе другой учёткой) или вне пределов
			}
			return err
		}
		return auditPasskey(ctx, q, se, a, "auth.passkey_add", id)
	})
	return id, err
}

// credentialParams — строка ключа из проверенного ответа: transports и формат в пределах CHECK.
func credentialParams(uid int64, cred *webauthn.Credential, name string) db.InsertAdminPasskeyParams {
	var tr []string
	for _, t := range cred.Transport {
		if s := string(t); len(s) <= 16 && !strings.Contains(s, ",") {
			tr = append(tr, s)
		}
	}
	trs := strings.Join(tr, ",")
	if len(trs) > 128 {
		trs = ""
	}
	var aaguid []byte
	if len(cred.Authenticator.AAGUID) == 16 {
		aaguid = cred.Authenticator.AAGUID
	}
	fmtName := cred.AttestationFormat
	if fmtName == "" || len(fmtName) > 32 {
		fmtName = "none"
	}
	return db.InsertAdminPasskeyParams{UserID: uid, CredentialID: cred.ID, PublicKey: cred.PublicKey,
		SignCount: int64(cred.Authenticator.SignCount), BackupEligible: cred.Flags.BackupEligible, BackupState: cred.Flags.BackupState,
		AttestationFmt: fmtName, Transports: trs, Aaguid: aaguid, Name: name}
}

func marshalOptions(v any) ([]byte, error) { return json.Marshal(v) }

// List — свои ключи (владелец из сессии).
func (p *Passkeys) List(ctx context.Context, tok string) ([]Passkey, error) {
	se, err := p.Auth.Session(ctx, tok)
	if err != nil {
		return nil, err
	}
	if !se.MFA {
		return nil, ErrMFAState
	}
	rows, err := db.New(p.DB).ListAdminPasskeys(ctx, se.UserID)
	if err != nil {
		return nil, err
	}
	out := make([]Passkey, 0, len(rows))
	for _, r := range rows {
		out = append(out, Passkey{ID: r.ID, Name: r.Name, Synced: r.BackupState, Created: r.CreatedAt.Time, LastUsed: r.LastUsedAt.Time})
	}
	return out, nil
}

// Revoke удаляет свой ключ после свежего кода TOTP; чужой или несуществующий — ErrNotFound.
// TOTP и коды восстановления остаются — удаление ключа не запирает учётку.
func (p *Passkeys) Revoke(ctx context.Context, tok, code string, id int64, a Actor) error {
	if err := p.requireKey(ctx, tok, 2, ErrLastPasskey); err != nil {
		return err
	}
	if err := p.Auth.Reauth(ctx, tok, code); err != nil {
		return err
	}
	se, err := p.Auth.Session(ctx, tok)
	if err != nil {
		return err
	}
	return p.tx(ctx, func(q *db.Queries) error {
		n, err := q.DeleteAdminPasskey(ctx, db.DeleteAdminPasskeyParams{ID: id, UserID: se.UserID})
		if err != nil {
			return err
		}
		if n != 1 {
			return ErrNotFound
		}
		return auditPasskey(ctx, q, se, a, "auth.passkey_revoke", id)
	})
}

// requireKey — при PasskeyRequired у учётки сессии должно быть не меньше min ключей, иначе errOut.
// Без PasskeyRequired — без проверки (поведение ADR 0023).
func (p *Passkeys) requireKey(ctx context.Context, tok string, min int32, errOut error) error {
	if !p.Auth.Policy.PasskeyRequired {
		return nil
	}
	se, err := p.Auth.Session(ctx, tok)
	if err != nil {
		return err
	}
	if !se.MFA {
		return ErrMFAState
	}
	n, err := db.New(p.DB).CountAdminPasskeys(ctx, se.UserID)
	if err != nil {
		return err
	}
	if n < min {
		return errOut
	}
	return nil
}

func (p *Passkeys) tx(ctx context.Context, f func(q *db.Queries) error) error {
	t, err := p.DB.Begin(ctx)
	if err != nil {
		return err
	}
	defer t.Rollback(ctx) //nolint:errcheck
	if err := f(db.New(t)); err != nil {
		return err
	}
	return t.Commit(ctx)
}

// auditPasskey — запись журнала: объект — номер записи ключа; без названия, credential ID и ключа.
func auditPasskey(ctx context.Context, q *db.Queries, se Session, a Actor, action string, id int64) error {
	ip := a.IP
	if len(ip) > 64 {
		ip = ip[:64]
	}
	return q.InsertAdminAudit(ctx, db.InsertAdminAuditParams{ActorID: pgtype.Int8{Int64: se.UserID, Valid: true}, Actor: se.Username, Action: action,
		ObjectType: "admin_passkey", ObjectID: pgtype.Int8{Int64: id, Valid: true}, Ip: ip, Details: []byte("{}")})
}
