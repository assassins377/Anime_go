package auth

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"net/url"
	"strings"
	"testing"
	"time"
)

// Тестовые векторы RFC 6238 (приложение B, SHA1, секрет "12345678901234567890"), последние 6 цифр.
func TestTOTPRFC6238(t *testing.T) {
	secret := []byte("12345678901234567890")
	for _, c := range []struct {
		unix int64
		want string
	}{{59, "287082"}, {1111111109, "081804"}, {1111111111, "050471"}, {1234567890, "005924"}, {2000000000, "279037"}, {20000000000, "353130"}} {
		if got := TOTPCode(secret, TOTPStep(time.Unix(c.unix, 0))); got != c.want {
			t.Errorf("T=%d: %s, want %s", c.unix, got, c.want)
		}
	}
	now := time.Unix(1111111111, 0)
	cur := TOTPStep(now)
	for d, want := range map[int64]bool{-2: false, -1: true, 0: true, 1: true, 2: false} {
		if got := matchTOTP(secret, TOTPCode(secret, cur+d), now) >= 0; got != want {
			t.Errorf("сдвиг %d: %v", d, got)
		}
	}
	for _, bad := range []string{"", "12345", "1234567", "abcdef"} {
		if matchTOTP(secret, bad, now) >= 0 {
			t.Errorf("%q принят", bad)
		}
	}
}

func TestOTPAuthURIAndBox(t *testing.T) {
	sec := []byte("12345678901234567890")
	u, err := url.Parse(OTPAuthURI("owner", sec))
	if err != nil || u.Scheme != "otpauth" || u.Host != "totp" || u.Query().Get("secret") != "GEZDGNBVGY3TQOJQGEZDGNBVGY3TQOJQ" || u.Query().Get("issuer") != Issuer {
		t.Fatalf("%v %v", u, err)
	}
	key := make([]byte, 32)
	_, _ = rand.Read(key)
	b, err := NewBox(key)
	if err != nil {
		t.Fatal(err)
	}
	sealed, _ := b.Seal(7, sec)
	if bytes.Contains(sealed, sec) {
		t.Fatal("секрет не зашифрован")
	}
	if got, err := b.Open(7, sealed); err != nil || !bytes.Equal(got, sec) {
		t.Fatal("расшифровка", err)
	}
	if _, err := b.Open(8, sealed); err == nil {
		t.Fatal("секрет одной учётки открылся для другой (AAD)")
	}
	if _, err := NewBox(key[:16]); err == nil {
		t.Fatal("короткий ключ принят")
	}
}

func mfaService(t *testing.T) (Service, *fakeStore, *time.Time) {
	now := time.Date(2026, 10, 31, 12, 0, 0, 0, time.UTC)
	st := newStore(t, &now)
	key := make([]byte, 32)
	_, _ = rand.Read(key)
	box, _ := NewBox(key)
	return Service{Q: st, Box: box, Now: func() time.Time { return now }}, st, &now
}

func TestEnrollVerifyReplayRecovery(t *testing.T) {
	s, st, now := mfaService(t)
	ctx := context.Background()
	tok, err := s.Login(ctx, "owner", "correct horse battery", "1.2.3.4")
	if err != nil {
		t.Fatal(err)
	}
	se, _ := s.Session(ctx, tok)
	if se.MFA || se.HasTOTP {
		t.Fatalf("после пароля сессия не повышена: %+v", se)
	}
	if _, err := s.VerifyMFA(ctx, tok, "000000"); !errors.Is(err, ErrMFAState) {
		t.Fatalf("проверка без TOTP: %v", err)
	}
	en, err := s.BeginEnroll(ctx, tok)
	if err != nil {
		t.Fatal(err)
	}
	en2, _ := s.BeginEnroll(ctx, tok)
	if en.Secret != en2.Secret {
		t.Fatal("повторный показ должен вернуть тот же секрет")
	}
	sec, _ := b32.DecodeString(strings.ReplaceAll(en.Secret, " ", ""))
	if _, _, err := s.CompleteEnroll(ctx, tok, "000000"); !errors.Is(err, ErrInvalid) && TOTPCode(sec, TOTPStep(*now)) != "000000" {
		t.Fatalf("неверный код настройки: %v", err)
	}
	code := TOTPCode(sec, TOTPStep(*now))
	tok2, codes, err := s.CompleteEnroll(ctx, tok, code)
	if err != nil || len(codes) != 10 || tok2 == tok {
		t.Fatalf("настройка: %v %d", err, len(codes))
	}
	if _, err := s.Session(ctx, tok); !errors.Is(err, ErrNoSession) {
		t.Fatal("старая сессия не отозвана при повышении")
	}
	if se, _ := s.Session(ctx, tok2); !se.MFA || !se.HasTOTP {
		t.Fatalf("новая сессия: %+v", se)
	}
	if bytes.Contains(st.secret[1], sec) {
		t.Fatal("секрет в хранилище открытым текстом")
	}
	// Новый вход: тот же код (тот же шаг) — повтор, отказ; код следующего шага — успех.
	tok3, _ := s.Login(ctx, "owner", "correct horse battery", "1.2.3.4")
	if _, err := s.VerifyMFA(ctx, tok3, code); !errors.Is(err, ErrInvalid) {
		t.Fatalf("повтор кода принят: %v", err)
	}
	*now = now.Add(30 * time.Second)
	tok4, err := s.VerifyMFA(ctx, tok3, TOTPCode(sec, TOTPStep(*now)))
	if err != nil {
		t.Fatal(err)
	}
	if se, _ := s.Session(ctx, tok4); !se.MFA {
		t.Fatal("сессия не повышена")
	}
	// Код восстановления: один раз, в любом регистре и с пробелами.
	tok5, _ := s.Login(ctx, "owner", "correct horse battery", "1.2.3.4")
	rc := strings.ToLower(strings.ReplaceAll(codes[3], "-", " "))
	if _, err := s.VerifyMFA(ctx, tok5, rc); err != nil {
		t.Fatalf("код восстановления: %v", err)
	}
	tok6, _ := s.Login(ctx, "owner", "correct horse battery", "1.2.3.4")
	if _, err := s.VerifyMFA(ctx, tok6, codes[3]); !errors.Is(err, ErrInvalid) {
		t.Fatalf("повторный код восстановления: %v", err)
	}
}

func TestMFAAttemptLimit(t *testing.T) {
	s, st, now := mfaService(t)
	s.Policy.MFALimit = 3
	ctx := context.Background()
	tok, _ := s.Login(ctx, "owner", "correct horse battery", "1.2.3.4")
	en, _ := s.BeginEnroll(ctx, tok)
	sec, _ := b32.DecodeString(strings.ReplaceAll(en.Secret, " ", ""))
	if _, _, err := s.CompleteEnroll(ctx, tok, TOTPCode(sec, TOTPStep(*now))); err != nil {
		t.Fatal(err)
	}
	tok2, _ := s.Login(ctx, "owner", "correct horse battery", "1.2.3.4")
	wrong := TOTPCode(sec, TOTPStep(*now)+5)
	for i := 0; i < 3; i++ {
		if _, err := s.VerifyMFA(ctx, tok2, wrong); !errors.Is(err, ErrInvalid) {
			t.Fatal(err)
		}
	}
	*now = now.Add(30 * time.Second)
	if _, err := s.VerifyMFA(ctx, tok2, TOTPCode(sec, TOTPStep(*now))); !errors.Is(err, ErrThrottled) {
		t.Fatalf("лимит: %v", err)
	}
	if _, err := s.Session(ctx, tok2); !errors.Is(err, ErrNoSession) {
		t.Fatal("после превышения лимита сессия должна быть отозвана")
	}
	_ = st
}
