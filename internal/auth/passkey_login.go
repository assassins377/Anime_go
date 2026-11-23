package auth

// Вход в админку по ключу доступа вместо пароля (ADR 0062): usernameless assertion,
// сессия ещё без второго фактора, далее TOTP. Пароль не отключается.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/go-webauthn/webauthn/protocol"
	"github.com/go-webauthn/webauthn/webauthn"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"goanime/internal/db"
)

func loginIPKey(ipKey string) string {
	ik := "ip:" + ipKey
	if len(ik) > 100 {
		ik = ik[:100]
	}
	return ik
}

func (s Service) reserveAttempt(ctx context.Context, key string) (int, error) {
	n, err := s.Q.ReserveLoginAttempt(ctx, db.ReserveLoginAttemptParams{Key: key, WindowSecs: s.Policy.withDefaults().Window.Seconds()})
	if err != nil {
		return 0, fmt.Errorf("auth: throttle: %w", err)
	}
	return int(n), nil
}

func (p *Passkeys) reserveLoginIP(ctx context.Context, ipKey string) error {
	n, err := p.Auth.reserveAttempt(ctx, loginIPKey(ipKey))
	if err != nil {
		return err
	}
	if n > p.Auth.Policy.withDefaults().IPLimit {
		return ErrThrottled
	}
	return nil
}

func (p *Passkeys) putDiscoverChallenge(ctx context.Context, q *db.Queries, tok string, sd *webauthn.SessionData) error {
	b, err := json.Marshal(sd)
	if err != nil {
		return err
	}
	now := p.Auth.now()
	_ = q.PurgeWebAuthnChallenges(ctx, pgtype.Timestamptz{Time: now, Valid: true})
	return q.PutWebAuthnChallenge(ctx, db.PutWebAuthnChallengeParams{SessionHash: HashToken(tok), Purpose: purposeDiscover, Data: b,
		ExpiresAt: pgtype.Timestamptz{Time: now.Add(ChallengeTTL), Valid: true}})
}

func (p *Passkeys) takeDiscoverChallenge(ctx context.Context, q *db.Queries, tok string) (webauthn.SessionData, error) {
	var sd webauthn.SessionData
	if len(tok) != 43 {
		return sd, ErrInvalid
	}
	r, err := q.TakeWebAuthnChallenge(ctx, db.TakeWebAuthnChallengeParams{SessionHash: HashToken(tok), Purpose: purposeDiscover})
	if errors.Is(err, pgx.ErrNoRows) {
		return sd, ErrInvalid
	}
	if err != nil {
		return sd, err
	}
	if r.UserID.Valid || !r.ExpiresAt.Valid || !p.Auth.now().Before(r.ExpiresAt.Time) {
		return sd, ErrInvalid
	}
	if err := json.Unmarshal(r.Data, &sd); err != nil || sd.Challenge == "" || len(sd.UserID) != 0 || sd.UserVerification != protocol.VerificationRequired {
		return sd, ErrInvalid
	}
	return sd, nil
}

// DiscoverOptions — параметры navigator.credentials.get без allowCredentials (usernameless).
// tok — значение cookie привязки вызова; пустое или неверное — выдаётся новое. Всегда настоящий
// вызов: наличие учеток и ключей не проверяется. Превышение IP-лимита — ErrThrottled.
func (p *Passkeys) DiscoverOptions(ctx context.Context, tok, ipKey string) ([]byte, string, error) {
	if err := p.reserveLoginIP(ctx, ipKey); err != nil {
		return nil, "", err
	}
	if len(tok) != 43 {
		var err error
		tok, err = newToken()
		if err != nil {
			return nil, "", err
		}
	}
	opts, sd, err := p.wa.BeginDiscoverableLogin(webauthn.WithUserVerification(protocol.VerificationRequired))
	if err != nil {
		return nil, "", fmt.Errorf("webauthn: begin discover: %w", err)
	}
	if err := p.putDiscoverChallenge(ctx, db.New(p.DB), tok, sd); err != nil {
		return nil, "", err
	}
	b, err := json.Marshal(opts)
	if err != nil {
		return nil, "", err
	}
	return b, tok, nil
}

// DiscoverLogin проверяет ответ ключа и создаёт новую сессию без второго фактора (как после
// пароля). Любая ошибка разбора, подписи, Origin, RP ID, UV, владения, счётчика, клона, BE,
// неизвестного или отключённого аккаунта — ErrInvalid (без перечисления учеток). Превышение
// лимита с адреса — ErrThrottled; запертое имя — тоже ErrInvalid. Сессия не повышается.
func (p *Passkeys) DiscoverLogin(ctx context.Context, tok string, body []byte, ipKey string) (string, error) {
	if err := p.reserveLoginIP(ctx, ipKey); err != nil {
		return "", err
	}
	q := db.New(p.DB)
	sd, err := p.takeDiscoverChallenge(ctx, q, tok)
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
	found, err := p.lookupDiscoverUser(ctx, q, parsed.Response.UserHandle)
	if err != nil {
		return "", err
	}
	cred, err := p.wa.ValidateDiscoverableLogin(func(rawID, userHandle []byte) (webauthn.User, error) {
		if !bytes.Equal(userHandle, found.handle) {
			return nil, ErrInvalid
		}
		return found, nil
	}, sd, parsed)
	if err != nil || cred == nil || cred.Authenticator.CloneWarning || !parsed.Response.AuthenticatorData.Flags.HasUserVerified() {
		return "", ErrInvalid
	}
	var row *db.ListAdminPasskeysRow
	for i := range found.rows {
		if bytes.Equal(found.rows[i].CredentialID, cred.ID) {
			row = &found.rows[i]
		}
	}
	if row == nil || row.BackupEligible != cred.Flags.BackupEligible {
		return "", ErrInvalid
	}
	n, uerr := q.UseAdminPasskey(ctx, db.UseAdminPasskeyParams{NewCount: int64(cred.Authenticator.SignCount), BackupState: cred.Flags.BackupState,
		ID: row.ID, UserID: found.id, OldCount: row.SignCount})
	if uerr != nil || n != 1 {
		return "", ErrInvalid
	}
	pol := p.Auth.Policy.withDefaults()
	ntok, err := newToken()
	if err != nil {
		return "", err
	}
	if err := p.Auth.Q.CreateAdminSession(ctx, db.CreateAdminSessionParams{TokenHash: HashToken(ntok), UserID: found.id,
		ExpiresAt: pgtype.Timestamptz{Time: p.Auth.now().Add(pol.SessionTTL), Valid: true}}); err != nil {
		return "", fmt.Errorf("auth: session: %w", err)
	}
	if err := p.Auth.Q.ClearLoginFailures(ctx, userKey(found.name)); err != nil {
		return "", fmt.Errorf("auth: throttle: %w", err)
	}
	if err := p.Auth.Q.RefundLoginAttempt(ctx, loginIPKey(ipKey)); err != nil {
		return "", fmt.Errorf("auth: throttle: %w", err)
	}
	return ntok, nil
}

// lookupDiscoverUser находит учётку по userHandle. Неизвестная, отключённая или запертая по
// имени — ErrInvalid; превышение не проверяется здесь для IP (уже учтено). Лимит имени — как
// у пароля: при превышении ErrInvalid, без проверки подписи у вызывающего (хендлер отвергает).
func (p *Passkeys) lookupDiscoverUser(ctx context.Context, q *db.Queries, handle []byte) (*waUser, error) {
	if len(handle) != 16 {
		return nil, ErrInvalid
	}
	r, err := q.AdminWebAuthnUserByHandle(ctx, handle)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrInvalid
		}
		return nil, err
	}
	n, err := p.Auth.reserveAttempt(ctx, userKey(r.Username))
	if err != nil {
		return nil, err
	}
	if n > p.Auth.Policy.withDefaults().UserLimit {
		return nil, ErrInvalid
	}
	if r.Disabled {
		return nil, ErrInvalid
	}
	return p.user(ctx, q, r.ID)
}
