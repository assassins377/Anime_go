package auth

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

// TestRoleCapabilities — матрица ролей (ADR 0027): модератору — только контент; неизвестное — запрет.
func TestRoleCapabilities(t *testing.T) {
	all := []Capability{CapContent, CapViewers, CapRightsApprove, CapKillSwitch, CapStaff, CapArticles, CapModeration}
	for _, c := range all {
		if !Can(RoleAdmin, c) {
			t.Errorf("admin: %s запрещено", c)
		}
		if Can(RoleModerator, c) != (c == CapContent || c == CapModeration) {
			t.Errorf("moderator: %s = %v", c, Can(RoleModerator, c))
		}
		for _, r := range []string{"", "Admin", "root", "viewer"} {
			if Can(r, c) {
				t.Errorf("роль %q: %s разрешено", r, c)
			}
		}
	}
	if Can(RoleAdmin, "unknown") || Can(RoleModerator, "") {
		t.Fatal("неизвестное право разрешено")
	}
}

// enrolled — учётка owner с включённым TOTP; возвращает секрет и коды восстановления.
func enrolled(t *testing.T, s Service, now *time.Time) ([]byte, []string) {
	t.Helper()
	ctx := context.Background()
	tok, err := s.Login(ctx, "owner", "correct horse battery", "1.2.3.4")
	if err != nil {
		t.Fatal(err)
	}
	en, err := s.BeginEnroll(ctx, tok)
	if err != nil {
		t.Fatal(err)
	}
	sec, _ := b32.DecodeString(strings.ReplaceAll(en.Secret, " ", ""))
	_, codes, err := s.CompleteEnroll(ctx, tok, TOTPCode(sec, TOTPStep(*now)))
	if err != nil {
		t.Fatal(err)
	}
	return sec, codes
}

// TestPasskeyRequiredPolicy — APP_ADMIN_PASSKEY_REQUIRED: с ключом — код и код восстановления не
// принимаются (и не расходуются); без ключа — короткая сессия с пометкой totp_fallback.
func TestPasskeyRequiredPolicy(t *testing.T) {
	ctx := context.Background()
	s, st, now := mfaService(t)
	sec, codes := enrolled(t, s, now)

	// Флаг выключен: обычный код, полный срок, способ totp / recovery.
	*now = now.Add(30 * time.Second)
	tok, _ := s.Login(ctx, "owner", "correct horse battery", "1.2.3.4")
	mt, err := s.VerifyMFA(ctx, tok, TOTPCode(sec, TOTPStep(*now)))
	if err != nil {
		t.Fatal(err)
	}
	if se, _ := s.Session(ctx, mt); se.AuthMethod != MethodTOTP || !se.expires.Equal(now.Add(12*time.Hour)) {
		t.Fatalf("без флага: %q %v", se.AuthMethod, se.expires)
	}
	tok, _ = s.Login(ctx, "owner", "correct horse battery", "1.2.3.4")
	mt, err = s.VerifyMFA(ctx, tok, codes[0])
	if se, _ := s.Session(ctx, mt); err != nil || se.AuthMethod != MethodRecovery {
		t.Fatalf("код восстановления без флага: %q %v", se.AuthMethod, err)
	}

	// Флаг включён, ключей нет: резерв по коду — срок FallbackTTL (по умолчанию 1 ч), пометка.
	s.Policy.PasskeyRequired = true
	*now = now.Add(30 * time.Second)
	tok, _ = s.Login(ctx, "owner", "correct horse battery", "1.2.3.4")
	mt, err = s.VerifyMFA(ctx, tok, TOTPCode(sec, TOTPStep(*now)))
	if err != nil {
		t.Fatal(err)
	}
	se, _ := s.Session(ctx, mt)
	if se.AuthMethod != MethodTOTPFallback || !se.expires.Equal(now.Add(time.Hour)) {
		t.Fatalf("резерв: %q %v", se.AuthMethod, se.expires)
	}
	tok, _ = s.Login(ctx, "owner", "correct horse battery", "1.2.3.4")
	mt, err = s.VerifyMFA(ctx, tok, codes[1])
	if se, _ := s.Session(ctx, mt); err != nil || se.AuthMethod != MethodTOTPFallback {
		t.Fatalf("код восстановления при флаге: %q %v", se.AuthMethod, err)
	}
	// Свой срок резерва; не дольше исходного абсолютного срока.
	s.Policy.FallbackTTL = 20 * time.Minute
	*now = now.Add(30 * time.Second)
	tok, _ = s.Login(ctx, "owner", "correct horse battery", "1.2.3.4")
	mt, _ = s.VerifyMFA(ctx, tok, TOTPCode(sec, TOTPStep(*now)))
	if se, _ := s.Session(ctx, mt); !se.expires.Equal(now.Add(20 * time.Minute)) {
		t.Fatalf("FallbackTTL: %v", se.expires)
	}
	s.Policy.FallbackTTL = 48 * time.Hour
	*now = now.Add(30 * time.Second)
	tok, _ = s.Login(ctx, "owner", "correct horse battery", "1.2.3.4")
	mt, _ = s.VerifyMFA(ctx, tok, TOTPCode(sec, TOTPStep(*now)))
	if se, _ := s.Session(ctx, mt); !se.expires.Equal(now.Add(12 * time.Hour)) {
		t.Fatalf("резерв длиннее сессии: %v", se.expires)
	}

	// Ключ есть: только ключ. Код и код восстановления — ErrPasskeyOnly без расхода и без учёта попытки.
	st.passkeys[1] = 1
	*now = now.Add(30 * time.Second)
	tok, _ = s.Login(ctx, "owner", "correct horse battery", "1.2.3.4")
	before := st.fails[mfaKey(1)]
	if _, err := s.VerifyMFA(ctx, tok, TOTPCode(sec, TOTPStep(*now))); !errors.Is(err, ErrPasskeyOnly) {
		t.Fatalf("код при ключе: %v", err)
	}
	if _, err := s.VerifyMFA(ctx, tok, codes[2]); !errors.Is(err, ErrPasskeyOnly) {
		t.Fatalf("код восстановления при ключе: %v", err)
	}
	if st.fails[mfaKey(1)] != before || st.lastStep[1] >= TOTPStep(*now) {
		t.Fatal("отказ «только ключ» расходует попытку или шаг кода")
	}
	if se, _ := s.Session(ctx, tok); se.MFA {
		t.Fatal("сессия повышена")
	}
	// Повторный код перед критическим действием остаётся TOTP (это не вход).
	if err := s.Reauth(ctx, mt, TOTPCode(sec, TOTPStep(*now))); err != nil {
		t.Fatalf("reauth: %v", err)
	}
	// Флаг выключен снова — код работает (откат политики без миграции).
	s.Policy.PasskeyRequired = false
	tok, _ = s.Login(ctx, "owner", "correct horse battery", "1.2.3.4")
	if _, err := s.VerifyMFA(ctx, tok, codes[2]); err != nil {
		t.Fatalf("без флага с ключом: %v", err)
	}
}

// TestTOTPSetupWithKeyRequired — учётка с ключом настраивает TOTP заново (после totp-reset):
// TOTP включается, но сессия не повышается — войти можно только ключом.
func TestTOTPSetupWithKeyRequired(t *testing.T) {
	ctx := context.Background()
	s, st, now := mfaService(t)
	s.Policy.PasskeyRequired = true
	st.passkeys[1] = 2
	tok, _ := s.Login(ctx, "owner", "correct horse battery", "1.2.3.4")
	en, err := s.BeginEnroll(ctx, tok)
	if err != nil {
		t.Fatal(err)
	}
	sec, _ := b32.DecodeString(strings.ReplaceAll(en.Secret, " ", ""))
	tok2, codes, err := s.CompleteEnroll(ctx, tok, TOTPCode(sec, TOTPStep(*now)))
	if err != nil || len(codes) != 10 || tok2 != tok {
		t.Fatalf("настройка: %v %d", err, len(codes))
	}
	if se, err := s.Session(ctx, tok2); err != nil || se.MFA || !se.HasTOTP {
		t.Fatalf("сессия после настройки при ключе: %+v %v", se, err)
	}
}

func TestEnrollCodeFormat(t *testing.T) {
	c, h, err := NewEnrollCode()
	if err != nil || len(c) != 39 || strings.Count(c, "-") != 7 || len(h) != 32 {
		t.Fatalf("%q %d %v", c, len(h), err)
	}
	c2, _, _ := NewEnrollCode()
	if c == c2 {
		t.Fatal("код не случаен")
	}
	n, ok := NormalizeEnrollCode(" " + strings.ToLower(strings.ReplaceAll(c, "-", " ")) + " ")
	if !ok || len(n) != 32 || string(EnrollHash(n)) != string(h) || string(EnrollHash(c)) != string(h) {
		t.Fatal("нормализация")
	}
	for _, bad := range []string{"", "123456", strings.Repeat("A", 31), strings.Repeat("1", 32), strings.Repeat("A", 65), c + "AAAA"} {
		if _, ok := NormalizeEnrollCode(bad); ok {
			t.Errorf("принят %q", bad)
		}
	}
}
