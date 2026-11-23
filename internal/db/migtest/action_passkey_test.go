package migtest

import (
	"bytes"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"goanime/internal/auth"
	"goanime/internal/auth/webauthntest"
)

func TestActionPasskeyConfirmAsAppRole(t *testing.T) {
	e := newPKEnv(t, 100)
	mtok := e.enroll("owner")
	a := webauthntest.New()
	e.register(mtok, "owner", a)
	actor := auth.Actor{IP: "192.0.2.1"}
	params := map[string]any{"disabled": true}
	const tid int64 = 7

	opts, err := e.pk.ConfirmOptions(e.ctx, mtok, auth.ActionStaffDisable, auth.TargetAdminUser, tid, params, actor)
	if err != nil {
		t.Fatal(err)
	}
	o, _ := webauthntest.ParseOptions(opts)
	if o.PublicKey.Challenge == "" {
		t.Fatal("нет challenge")
	}

	// Чужая привязка не потребляет вызов.
	if err := e.pk.Confirm(e.ctx, mtok, auth.ActionStaffEnable, auth.TargetAdminUser, tid, params, a.Get(o.PublicKey.Challenge, pkRP, pkOrigin), actor); !errors.Is(err, auth.ErrInvalid) {
		t.Fatalf("чужое действие: %v", err)
	}
	if err := e.pk.Confirm(e.ctx, mtok, auth.ActionStaffDisable, auth.TargetAdminUser, tid+1, params, a.Get(o.PublicKey.Challenge, pkRP, pkOrigin), actor); !errors.Is(err, auth.ErrInvalid) {
		t.Fatalf("чужая цель: %v", err)
	}
	if err := e.pk.Confirm(e.ctx, mtok, auth.ActionStaffDisable, auth.TargetAdminUser, tid, map[string]any{"disabled": false}, a.Get(o.PublicKey.Challenge, pkRP, pkOrigin), actor); !errors.Is(err, auth.ErrInvalid) {
		t.Fatalf("чужие параметры: %v", err)
	}

	if err := e.pk.Confirm(e.ctx, mtok, auth.ActionStaffDisable, auth.TargetAdminUser, tid, params, a.Get(o.PublicKey.Challenge, pkRP, pkOrigin), actor); err != nil {
		t.Fatalf("успех: %v", err)
	}
	if e.count(`SELECT count(*) FROM admin_audit_log WHERE action = 'auth.action_passkey'`) != 1 {
		t.Fatal("нет журнала успеха")
	}
	var used int
	if err := e.owner.QueryRow(e.ctx, `SELECT count(*) FROM admin_webauthn_credentials WHERE user_id = (SELECT id FROM admin_users WHERE username = 'owner') AND last_used_at IS NOT NULL`).Scan(&used); err != nil || used != 1 {
		t.Fatalf("ключ не отмечен использованным: %d %v", used, err)
	}
	// Повтор того же вызова.
	if err := e.pk.Confirm(e.ctx, mtok, auth.ActionStaffDisable, auth.TargetAdminUser, tid, params, a.Get(o.PublicKey.Challenge, pkRP, pkOrigin), actor); !errors.Is(err, auth.ErrInvalid) {
		t.Fatalf("повтор: %v", err)
	}
	if e.count(`SELECT count(*) FROM admin_audit_log WHERE action = 'auth.action_passkey_denied' AND details->>'reason' = 'binding'`) < 1 {
		t.Fatal("нет журнала отказа (повтор)")
	}

	// Истечение.
	opts, err = e.pk.ConfirmOptions(e.ctx, mtok, auth.ActionViewerDisable, auth.TargetViewerUser, 3, params, actor)
	if err != nil {
		t.Fatal(err)
	}
	o, _ = webauthntest.ParseOptions(opts)
	*e.clk = e.clk.Add(auth.ChallengeTTL + time.Second)
	if err := e.pk.Confirm(e.ctx, mtok, auth.ActionViewerDisable, auth.TargetViewerUser, 3, params, a.Get(o.PublicKey.Challenge, pkRP, pkOrigin), actor); !errors.Is(err, auth.ErrInvalid) {
		t.Fatalf("истёкший: %v", err)
	}
	var reason string
	if err := e.owner.QueryRow(e.ctx, `SELECT details->>'reason' FROM admin_audit_log WHERE action = 'auth.action_passkey_denied' ORDER BY id DESC LIMIT 1`).Scan(&reason); err != nil || reason != "expired" {
		t.Fatalf("причина истечения: %q %v", reason, err)
	}

	// Чужой ключ (вторая учётка).
	smtok := e.enroll("second")
	b := webauthntest.New()
	e.register(smtok, "second", b)
	opts, err = e.pk.ConfirmOptions(e.ctx, mtok, auth.ActionStaffDisable, auth.TargetAdminUser, tid, params, actor)
	if err != nil {
		t.Fatal(err)
	}
	o, _ = webauthntest.ParseOptions(opts)
	if err := e.pk.Confirm(e.ctx, mtok, auth.ActionStaffDisable, auth.TargetAdminUser, tid, params, b.Get(o.PublicKey.Challenge, pkRP, pkOrigin), actor); !errors.Is(err, auth.ErrInvalid) {
		t.Fatalf("чужой ключ: %v", err)
	}

	// Нет ключей.
	low := newPKEnv(t, 100)
	tok := low.enroll("owner")
	if _, err := low.pk.ConfirmOptions(low.ctx, tok, auth.ActionStaffDisable, auth.TargetAdminUser, 1, params, actor); !errors.Is(err, auth.ErrNoPasskey) {
		t.Fatalf("без ключа: %v", err)
	}
	if low.count(`SELECT count(*) FROM admin_audit_log WHERE action = 'auth.action_passkey_denied' AND details->>'reason' = 'no_passkey'`) != 1 {
		t.Fatal("нет журнала no_passkey")
	}

	// Материал ключа в журнал не попадает.
	var det []byte
	_ = e.owner.QueryRow(e.ctx, `SELECT details FROM admin_audit_log WHERE action LIKE 'auth.action_passkey%' ORDER BY id DESC LIMIT 1`).Scan(&det)
	if json.Valid(det) && (len(det) > 0 && (bytes.Contains(det, []byte("publicKey")) || bytes.Contains(det, []byte("rawId")) || bytes.Contains(det, []byte("clientDataJSON")) || bytes.Contains(det, []byte("challenge")))) {
		t.Fatalf("секреты в журнале: %s", det)
	}
}
