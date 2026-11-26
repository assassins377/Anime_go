package auth

// Подтверждение критического действия ключом доступа (ADR 0064): одноразовый вызов,
// привязанный к сессии, действию, цели и параметрам. Пароль и TOTP не принимаются.

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"

	"github.com/go-webauthn/webauthn/protocol"
	"github.com/go-webauthn/webauthn/webauthn"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"goanime/internal/db"
)

// Действия, которые подтверждаются ключом при флаге admin_action_passkey_confirm.
const (
	ActionStaffDisable     = "staff.disable"
	ActionStaffEnable      = "staff.enable"
	ActionViewerDisable    = "viewer.disable"
	ActionViewerEnable     = "viewer.enable"
	ActionStaffGrantAdmin  = "staff.grant_admin"
	ActionStaffRevokeAdmin = "staff.revoke_admin"
	// Удаление тайтла и эпизода модератором (ADR 0069): только ключ, без запасного кода.
	ActionAnimeDelete   = "anime.delete"
	ActionEpisodeDelete = "episode.delete"
	ActionFrameDelete   = "anime.frame_delete"

	TargetAdminUser  = "admin_user"
	TargetViewerUser = "viewer_user"
	TargetAnime      = "anime"
	TargetEpisode    = "episode"
	TargetAnimeFrame = "anime_frame"
)

// ModeratorAction — действия, которые модератор может подтверждать ключом (ADR 0069).
// Остальные действия подтверждает только Admin (их маршруты и так только для Admin).
func ModeratorAction(action string) bool {
	return action == ActionAnimeDelete || action == ActionEpisodeDelete || action == ActionFrameDelete
}

// ActionConfirmDenied — отказ в подтверждении (журнал auth.action_passkey_denied, без секретов).
type ActionConfirmDenied struct {
	Reason string // no_passkey, invalid, expired, binding, credential, uv, clone, throttle, parse, session
	err    error
}

func (e ActionConfirmDenied) Error() string { return e.err.Error() }
func (e ActionConfirmDenied) Unwrap() error { return e.err }

func deny(reason string, err error) error {
	if err == nil {
		err = ErrInvalid
	}
	return ActionConfirmDenied{Reason: reason, err: err}
}

func knownAction(action, targetType string) bool {
	switch action {
	case ActionStaffDisable, ActionStaffEnable, ActionStaffGrantAdmin, ActionStaffRevokeAdmin:
		return targetType == TargetAdminUser
	case ActionViewerDisable, ActionViewerEnable:
		return targetType == TargetViewerUser
	case ActionAnimeDelete:
		return targetType == TargetAnime
	case ActionEpisodeDelete:
		return targetType == TargetEpisode
	case ActionFrameDelete:
		return targetType == TargetAnimeFrame
	}
	return false
}

// CanonicalActionParams — стабильный JSON параметров (ключи картами сортирует encoding/json)
// и его sha256: привязка вызова к точным параметрам (например, новая роль).
func CanonicalActionParams(params map[string]any) (body, hash []byte, err error) {
	if params == nil {
		params = map[string]any{}
	}
	body, err = json.Marshal(params)
	if err != nil {
		return nil, nil, err
	}
	sum := sha256.Sum256(body)
	return body, sum[:], nil
}

func actionPKKey(uid int64) string {
	return "actionpk:" + strconv.FormatInt(uid, 10)
}

func (p *Passkeys) reserveActionConfirm(ctx context.Context, uid int64) error {
	pol := p.Auth.Policy.withDefaults()
	n, err := p.Auth.reserveAttempt(ctx, actionPKKey(uid))
	if err != nil {
		return err
	}
	if n > pol.MFALimit {
		return ErrThrottled
	}
	return nil
}

func (p *Passkeys) auditAction(ctx context.Context, q *db.Queries, se Session, ip, action, result, reason, targetType string, targetID int64) error {
	if len(ip) > 64 {
		ip = ip[:64]
	}
	det, err := json.Marshal(map[string]any{"action": action, "target_type": targetType, "target_id": targetID, "result": result, "reason": reason})
	if err != nil {
		return err
	}
	name := "auth.action_passkey"
	if result != "ok" {
		name = "auth.action_passkey_denied"
	}
	return q.InsertAdminAudit(ctx, db.InsertAdminAuditParams{ActorID: pgtype.Int8{Int64: se.UserID, Valid: true}, Actor: se.Username, Action: name,
		ObjectType: targetType, ObjectID: pgtype.Int8{Int64: targetID, Valid: targetID > 0}, Ip: ip, Details: det})
}

func (p *Passkeys) putActionChallenge(ctx context.Context, q *db.Queries, se Session, action, targetType string, targetID int64, paramsHash []byte, sd *webauthn.SessionData) error {
	b, err := json.Marshal(sd)
	if err != nil {
		return err
	}
	now := p.Auth.now()
	_ = q.PurgeWebAuthnActionChallenges(ctx, pgtype.Timestamptz{Time: now, Valid: true})
	return q.PutWebAuthnActionChallenge(ctx, db.PutWebAuthnActionChallengeParams{
		SessionHash: se.hash, Purpose: action, UserID: se.UserID, TargetType: targetType, TargetID: targetID,
		ParamsHash: paramsHash, Data: b, ExpiresAt: pgtype.Timestamptz{Time: now.Add(ChallengeTTL), Valid: true},
	})
}

func (p *Passkeys) takeActionChallenge(ctx context.Context, q *db.Queries, se Session, action, targetType string, targetID int64, paramsHash []byte) (webauthn.SessionData, error) {
	var sd webauthn.SessionData
	r, err := q.TakeWebAuthnActionChallenge(ctx, db.TakeWebAuthnActionChallengeParams{
		SessionHash: se.hash, Purpose: action, UserID: se.UserID, TargetType: targetType, TargetID: targetID, ParamsHash: paramsHash,
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return sd, deny("binding", ErrInvalid)
	}
	if err != nil {
		return sd, err
	}
	if !r.ExpiresAt.Valid || !p.Auth.now().Before(r.ExpiresAt.Time) {
		return sd, deny("expired", ErrInvalid)
	}
	if err := json.Unmarshal(r.Data, &sd); err != nil || sd.Challenge == "" || sd.UserVerification != protocol.VerificationRequired {
		return sd, deny("invalid", ErrInvalid)
	}
	return sd, nil
}

func (p *Passkeys) actionSession(ctx context.Context, tok string) (Session, error) {
	se, err := p.Auth.Session(ctx, tok)
	if err != nil {
		return Session{}, deny("session", err)
	}
	if !se.MFA {
		return Session{}, deny("session", ErrMFAState)
	}
	return se, nil
}

// ConfirmOptions — параметры navigator.credentials.get для подтверждения конкретного действия.
// Нет ключей — ErrNoPasskey. Неизвестное действие — ErrInvalid. Вызов одноразовый, на ChallengeTTL,
// привязан к сессии, действию, цели и хешу params (канонический JSON).
func (p *Passkeys) ConfirmOptions(ctx context.Context, tok, action, targetType string, targetID int64, params map[string]any, a Actor) ([]byte, error) {
	se, err := p.actionSession(ctx, tok)
	if err != nil {
		return nil, err
	}
	if targetID < 1 || !knownAction(action, targetType) {
		_ = p.auditAction(ctx, db.New(p.DB), se, a.IP, action, "denied", "invalid", targetType, targetID)
		return nil, deny("invalid", ErrInvalid)
	}
	if err := p.reserveActionConfirm(ctx, se.UserID); err != nil {
		if errors.Is(err, ErrThrottled) {
			_ = p.auditAction(ctx, db.New(p.DB), se, a.IP, action, "denied", "throttle", targetType, targetID)
			return nil, deny("throttle", ErrThrottled)
		}
		return nil, err
	}
	_, paramsHash, err := CanonicalActionParams(params)
	if err != nil {
		return nil, err
	}
	q := db.New(p.DB)
	u, err := p.user(ctx, q, se.UserID)
	if err != nil {
		return nil, err
	}
	if len(u.creds) == 0 {
		_ = p.auditAction(ctx, q, se, a.IP, action, "denied", "no_passkey", targetType, targetID)
		return nil, deny("no_passkey", ErrNoPasskey)
	}
	opts, sd, err := p.wa.BeginLogin(u, webauthn.WithUserVerification(protocol.VerificationRequired))
	if err != nil {
		return nil, fmt.Errorf("webauthn: begin confirm: %w", err)
	}
	if err := p.putActionChallenge(ctx, q, se, action, targetType, targetID, paramsHash, sd); err != nil {
		return nil, err
	}
	return json.Marshal(opts)
}

// Confirm проверяет ответ ключа для данного действия и привязки. Успех обновляет счётчик подписи.
// Чужое действие/цель/параметры, повтор, истечение, чужой ключ, нет UV или клон — отказ (журнал с причиной).
func (p *Passkeys) Confirm(ctx context.Context, tok, action, targetType string, targetID int64, params map[string]any, body []byte, a Actor) error {
	se, err := p.actionSession(ctx, tok)
	if err != nil {
		return err
	}
	if targetID < 1 || !knownAction(action, targetType) {
		_ = p.auditAction(ctx, db.New(p.DB), se, a.IP, action, "denied", "invalid", targetType, targetID)
		return deny("invalid", ErrInvalid)
	}
	if err := p.reserveActionConfirm(ctx, se.UserID); err != nil {
		if errors.Is(err, ErrThrottled) {
			_ = p.auditAction(ctx, db.New(p.DB), se, a.IP, action, "denied", "throttle", targetType, targetID)
			return deny("throttle", ErrThrottled)
		}
		return err
	}
	_, paramsHash, err := CanonicalActionParams(params)
	if err != nil {
		return err
	}
	q := db.New(p.DB)
	sd, err := p.takeActionChallenge(ctx, q, se, action, targetType, targetID, paramsHash)
	if err != nil {
		if d, ok := err.(ActionConfirmDenied); ok {
			_ = p.auditAction(ctx, q, se, a.IP, action, "denied", d.Reason, targetType, targetID)
		}
		return err
	}
	if len(body) == 0 || len(body) > PasskeyBodyMax {
		_ = p.auditAction(ctx, q, se, a.IP, action, "denied", "parse", targetType, targetID)
		return deny("parse", ErrInvalid)
	}
	parsed, err := protocol.ParseCredentialRequestResponseBytes(body)
	if err != nil {
		_ = p.auditAction(ctx, q, se, a.IP, action, "denied", "parse", targetType, targetID)
		return deny("parse", ErrInvalid)
	}
	u, err := p.user(ctx, q, se.UserID)
	if err != nil {
		return err
	}
	if len(u.creds) == 0 {
		_ = p.auditAction(ctx, q, se, a.IP, action, "denied", "no_passkey", targetType, targetID)
		return deny("no_passkey", ErrNoPasskey)
	}
	cred, err := p.wa.ValidateLogin(u, sd, parsed)
	if err != nil {
		_ = p.auditAction(ctx, q, se, a.IP, action, "denied", "credential", targetType, targetID)
		return deny("credential", ErrInvalid)
	}
	if cred == nil || !parsed.Response.AuthenticatorData.Flags.HasUserVerified() {
		_ = p.auditAction(ctx, q, se, a.IP, action, "denied", "uv", targetType, targetID)
		return deny("uv", ErrInvalid)
	}
	if cred.Authenticator.CloneWarning {
		_ = p.auditAction(ctx, q, se, a.IP, action, "denied", "clone", targetType, targetID)
		return deny("clone", ErrInvalid)
	}
	var row *db.ListAdminPasskeysRow
	for i := range u.rows {
		if bytes.Equal(u.rows[i].CredentialID, cred.ID) {
			row = &u.rows[i]
		}
	}
	if row == nil || row.BackupEligible != cred.Flags.BackupEligible {
		_ = p.auditAction(ctx, q, se, a.IP, action, "denied", "credential", targetType, targetID)
		return deny("credential", ErrInvalid)
	}
	n, uerr := q.UseAdminPasskey(ctx, db.UseAdminPasskeyParams{NewCount: int64(cred.Authenticator.SignCount), BackupState: cred.Flags.BackupState,
		ID: row.ID, UserID: se.UserID, OldCount: row.SignCount})
	if uerr != nil || n != 1 {
		_ = p.auditAction(ctx, q, se, a.IP, action, "denied", "invalid", targetType, targetID)
		return deny("invalid", ErrInvalid)
	}
	_ = p.Auth.Q.ClearLoginFailures(ctx, actionPKKey(se.UserID))
	if err := p.auditAction(ctx, q, se, a.IP, action, "ok", "", targetType, targetID); err != nil {
		return err
	}
	return nil
}
