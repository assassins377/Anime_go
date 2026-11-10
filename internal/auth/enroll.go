package auth

// Регистрация первого ключа доступа по одноразовому коду из bin/admin passkey-enroll (ADR 0027).
// Код даёт доступ только к регистрации ключа своей учётки: не повышает и не создаёт сессию админки.
// В БД — только sha256 кода; срок 15 минут; потребление — один UPDATE … RETURNING в транзакции с
// записью ключа и журнала; после регистрации все сессии учётки отзываются (вход заново — ключом).

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base32"
	"errors"
	"fmt"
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
	// EnrollTTL — срок кода регистрации (не больше 15 минут — CHECK в 00023).
	EnrollTTL = 15 * time.Minute
	// EnrollIPLimit — запросов к страницам регистрации по коду с адреса/подсети за окно Policy.Window.
	EnrollIPLimit = 20

	purposeEnroll = "enroll"
	enrollBytes   = 20 // 160 бит → 32 символа base32
)

// ErrEnrollCode — код неверен, истёк, отозван, уже использован или учётка заблокирована (наружу одно сообщение).
var ErrEnrollCode = errors.New("auth: код регистрации неверен или истёк")

var enrollEnc = base32.StdEncoding.WithPadding(base32.NoPadding)

// NewEnrollCode — новый код (для вывода оператору группами по 4) и его sha256 для БД.
func NewEnrollCode() (string, []byte, error) {
	b := make([]byte, enrollBytes)
	if _, err := rand.Read(b); err != nil {
		return "", nil, err
	}
	raw := enrollEnc.EncodeToString(b)
	var g []string
	for i := 0; i < len(raw); i += 4 {
		g = append(g, raw[i:i+4])
	}
	return strings.Join(g, "-"), EnrollHash(raw), nil
}

// NormalizeEnrollCode — верхний регистр без пробелов и дефисов; ok=false — не похоже на код.
func NormalizeEnrollCode(s string) (string, bool) {
	if len(s) > 64 {
		return "", false
	}
	c := strings.Map(func(r rune) rune {
		switch {
		case r == ' ' || r == '-':
			return -1
		case r >= 'a' && r <= 'z':
			return r - 'a' + 'A'
		}
		return r
	}, s)
	if len(c) != 32 {
		return "", false
	}
	if _, err := enrollEnc.DecodeString(c); err != nil {
		return "", false
	}
	return c, true
}

// EnrollHash — sha256 нормализованного кода.
func EnrollHash(code string) []byte {
	c, _ := NormalizeEnrollCode(code)
	h := sha256.Sum256([]byte("enroll:" + c))
	return h[:]
}

// EnrollUser — учётка, для которой выдан действующий код.
type EnrollUser struct {
	ID       int64
	Username string
	Expires  time.Time
}

// EnrollGuard — лимит запросов к регистрации по коду с адреса (резерв до проверки, как у входа).
func (p *Passkeys) EnrollGuard(ctx context.Context, ipKey string) error {
	k := "enroll:" + ipKey
	if len(k) > 100 {
		k = k[:100]
	}
	n, err := p.Auth.Q.ReserveLoginAttempt(ctx, db.ReserveLoginAttemptParams{Key: k, WindowSecs: p.Auth.Policy.withDefaults().Window.Seconds()})
	if err != nil {
		return fmt.Errorf("auth: throttle: %w", err)
	}
	if n > EnrollIPLimit {
		return ErrThrottled
	}
	return nil
}

// EnrollCheck — действующий код: учётка и срок. Иначе ErrEnrollCode.
func (p *Passkeys) EnrollCheck(ctx context.Context, code string) (EnrollUser, error) {
	if _, ok := NormalizeEnrollCode(code); !ok {
		return EnrollUser{}, ErrEnrollCode
	}
	r, err := db.New(p.DB).GetAdminEnrollment(ctx, EnrollHash(code))
	if errors.Is(err, pgx.ErrNoRows) {
		return EnrollUser{}, ErrEnrollCode
	}
	if err != nil {
		return EnrollUser{}, err
	}
	if !r.ExpiresAt.Valid || !p.Auth.now().Before(r.ExpiresAt.Time) {
		return EnrollUser{}, ErrEnrollCode
	}
	return EnrollUser{ID: r.UserID, Username: r.Username, Expires: r.ExpiresAt.Time}, nil
}

// enrollSession — ключ вызова регистрации по коду: sha256 кода (не токен сессии), назначение enroll.
func enrollSession(code string, uid int64) Session {
	return Session{UserID: uid, hash: EnrollHash(code)}
}

// EnrollOptions — параметры navigator.credentials.create для учётки кода.
func (p *Passkeys) EnrollOptions(ctx context.Context, code string) ([]byte, error) {
	eu, err := p.EnrollCheck(ctx, code)
	if err != nil {
		return nil, err
	}
	q := db.New(p.DB)
	u, err := p.user(ctx, q, eu.ID)
	if err != nil {
		if errors.Is(err, ErrNoSession) {
			return nil, ErrEnrollCode
		}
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
	if err := p.putChallenge(ctx, q, enrollSession(code, eu.ID), purposeEnroll, sd); err != nil {
		return nil, err
	}
	return marshalOptions(opts)
}

// EnrollComplete проверяет ответ устройства и в одной транзакции: потребляет код (одноразово), сохраняет
// ключ, отзывает все сессии учётки и пишет журнал auth.passkey_enroll. Ошибка проверки — ErrInvalid.
func (p *Passkeys) EnrollComplete(ctx context.Context, code, name string, body []byte, a Actor) (EnrollUser, error) {
	name = strings.TrimSpace(name)
	if name == "" || len([]rune(name)) > 64 {
		return EnrollUser{}, ErrPasskeyName
	}
	eu, err := p.EnrollCheck(ctx, code)
	if err != nil {
		return EnrollUser{}, err
	}
	q := db.New(p.DB)
	se := enrollSession(code, eu.ID)
	sd, err := p.takeChallenge(ctx, q, se, purposeEnroll)
	if err != nil {
		return EnrollUser{}, err
	}
	if len(body) == 0 || len(body) > PasskeyBodyMax {
		return EnrollUser{}, ErrInvalid
	}
	parsed, err := protocol.ParseCredentialCreationResponseBytes(body)
	if err != nil {
		return EnrollUser{}, ErrInvalid
	}
	u, err := p.user(ctx, q, eu.ID)
	if err != nil {
		return EnrollUser{}, ErrEnrollCode
	}
	cred, err := p.wa.CreateCredential(u, sd, parsed)
	if err != nil || !cred.Flags.UserVerified || !cred.Flags.UserPresent {
		return EnrollUser{}, ErrInvalid
	}
	in := credentialParams(eu.ID, cred, name)
	err = p.tx(ctx, func(q *db.Queries) error {
		r, err := q.UseAdminEnrollment(ctx, EnrollHash(code))
		if errors.Is(err, pgx.ErrNoRows) || (err == nil && r.UserID != eu.ID) {
			return ErrEnrollCode // параллельная регистрация тем же кодом уже прошла
		}
		if err != nil {
			return err
		}
		n, err := q.CountAdminPasskeys(ctx, eu.ID)
		if err != nil {
			return err
		}
		if n >= PasskeyMax {
			return ErrPasskeyLimit
		}
		id, err := q.InsertAdminPasskey(ctx, in)
		if err != nil {
			var pe *pgconn.PgError
			if errors.As(err, &pe) && (pe.Code == "23505" || pe.Code == "23514") {
				return ErrInvalid
			}
			return err
		}
		revoked, err := q.RevokeAdminSessionsByUser(ctx, eu.ID)
		if err != nil {
			return err
		}
		ip := a.IP
		if len(ip) > 64 {
			ip = ip[:64]
		}
		det := fmt.Appendf(nil, `{"enrollment_id":%d,"sessions_revoked":%d}`, r.ID, revoked)
		return q.InsertAdminAudit(ctx, db.InsertAdminAuditParams{ActorID: pgtype.Int8{Int64: eu.ID, Valid: true}, Actor: eu.Username,
			Action: "auth.passkey_enroll", ObjectType: "admin_passkey", ObjectID: pgtype.Int8{Int64: id, Valid: true}, Ip: ip, Details: det})
	})
	if err != nil {
		return EnrollUser{}, err
	}
	return eu, nil
}
