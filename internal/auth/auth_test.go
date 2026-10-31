package auth

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"goanime/internal/db"
)

type fakeSession struct {
	userID             int64
	created, last, exp time.Time
	revoked            bool
}

type fakeStore struct {
	mu       sync.Mutex
	now      *time.Time
	users    map[string]db.GetAdminUserByUsernameRow
	sessions map[string]*fakeSession
	fails    map[string]int32
	touches  int
}

func newStore(t *testing.T, now *time.Time) *fakeStore {
	t.Helper()
	h, err := HashPassword("correct horse battery")
	if err != nil {
		t.Fatal(err)
	}
	return &fakeStore{now: now, sessions: map[string]*fakeSession{}, fails: map[string]int32{},
		users: map[string]db.GetAdminUserByUsernameRow{
			"owner": {ID: 1, Username: "owner", PasswordHash: h},
			"gone":  {ID: 2, Username: "gone", PasswordHash: h, Disabled: true},
		}}
}

func (f *fakeStore) GetAdminUserByUsername(_ context.Context, u string) (db.GetAdminUserByUsernameRow, error) {
	r, ok := f.users[u]
	if !ok {
		return r, pgx.ErrNoRows
	}
	return r, nil
}
func (f *fakeStore) CreateAdminSession(_ context.Context, a db.CreateAdminSessionParams) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.sessions[string(a.TokenHash)] = &fakeSession{userID: a.UserID, created: *f.now, last: *f.now, exp: a.ExpiresAt.Time}
	return nil
}
func (f *fakeStore) GetAdminSession(_ context.Context, h []byte) (db.GetAdminSessionRow, error) {
	s, ok := f.sessions[string(h)]
	if !ok || s.revoked {
		return db.GetAdminSessionRow{}, pgx.ErrNoRows
	}
	for _, u := range f.users {
		if u.ID == s.userID && !u.Disabled {
			ts := func(t time.Time) pgtype.Timestamptz { return pgtype.Timestamptz{Time: t, Valid: true} }
			return db.GetAdminSessionRow{UserID: u.ID, Username: u.Username, CreatedAt: ts(s.created), LastSeenAt: ts(s.last), ExpiresAt: ts(s.exp)}, nil
		}
	}
	return db.GetAdminSessionRow{}, pgx.ErrNoRows
}
func (f *fakeStore) TouchAdminSession(_ context.Context, h []byte) error {
	f.touches++
	f.sessions[string(h)].last = *f.now
	return nil
}
func (f *fakeStore) RevokeAdminSession(_ context.Context, h []byte) error {
	if s, ok := f.sessions[string(h)]; ok {
		s.revoked = true
	}
	return nil
}
func (f *fakeStore) LoginFailures(_ context.Context, a db.LoginFailuresParams) (int32, error) {
	return f.fails[a.Key], nil
}
func (f *fakeStore) RecordLoginFailure(_ context.Context, a db.RecordLoginFailureParams) error {
	f.fails[a.Key]++
	return nil
}
func (f *fakeStore) ClearLoginFailures(_ context.Context, k string) error {
	f.fails[k] = 0
	return nil
}

func TestPasswordHash(t *testing.T) {
	h, err := HashPassword("correct horse battery")
	if err != nil || !strings.HasPrefix(h, "$argon2id$v=19$m=65536,t=2,p=1$") {
		t.Fatalf("%q %v", h, err)
	}
	h2, _ := HashPassword("correct horse battery")
	if h == h2 {
		t.Fatal("соль не случайна")
	}
	if ok, err := VerifyPassword("correct horse battery", h); !ok || err != nil {
		t.Fatal("верный пароль не принят", err)
	}
	if ok, _ := VerifyPassword("correct horse batterY", h); ok {
		t.Fatal("неверный пароль принят")
	}
	if _, err := HashPassword("short"); err == nil {
		t.Fatal("короткий пароль принят")
	}
	for _, bad := range []string{"", "$argon2i$v=19$m=65536,t=2,p=1$c2FsdHNhbHQ$aGFzaGhhc2hoYXNoaGFzaA", "$argon2id$v=19$m=1,t=2,p=1$c2FsdHNhbHQ$aGFzaGhhc2hoYXNoaGFzaA", "plain"} {
		if ok, err := VerifyPassword("x", bad); ok || err == nil {
			t.Errorf("испорченный хеш %q принят", bad)
		}
	}
}

func TestLoginAndSession(t *testing.T) {
	now := time.Date(2026, 10, 31, 12, 0, 0, 0, time.UTC)
	st := newStore(t, &now)
	s := Service{Q: st, Now: func() time.Time { return now }}
	ctx := context.Background()

	for _, c := range []struct{ user, pass string }{{"owner", "wrong password!"}, {"nobody", "correct horse battery"}, {"gone", "correct horse battery"}, {"BAD NAME", "x"}} {
		if _, err := s.Login(ctx, c.user, c.pass, "1.2.3.4"); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: ожидался общий ErrInvalid, получено %v", c.user, err)
		}
	}
	tok, err := s.Login(ctx, " Owner ", "correct horse battery", "1.2.3.4")
	if err != nil || len(tok) != 43 {
		t.Fatalf("вход: %q %v", tok, err)
	}
	if _, ok := st.sessions[string(HashToken(tok))]; !ok || len(st.sessions) != 1 {
		t.Fatal("в хранилище должен быть только хеш токена")
	}
	for k := range st.sessions {
		if strings.Contains(k, tok) {
			t.Fatal("токен хранится открыто")
		}
	}
	if se, err := s.Session(ctx, tok); err != nil || se.Username != "owner" {
		t.Fatalf("сессия: %+v %v", se, err)
	}
	// Простой < 1 мин — без записи; ≥ 1 мин — last_seen продлевается.
	now = now.Add(2 * time.Minute)
	if _, err := s.Session(ctx, tok); err != nil || st.touches != 1 {
		t.Fatalf("touch: %d %v", st.touches, err)
	}
	// Idle 30 мин → сессия истекла и отозвана.
	now = now.Add(31 * time.Minute)
	if _, err := s.Session(ctx, tok); !errors.Is(err, ErrNoSession) {
		t.Fatalf("idle: %v", err)
	}
	// Абсолютный срок 12 ч при постоянной активности.
	now = now.Add(time.Minute)
	tok2, _ := s.Login(ctx, "owner", "correct horse battery", "1.2.3.4")
	for i := 0; i < 12*3; i++ {
		now = now.Add(20 * time.Minute)
		if _, err := s.Session(ctx, tok2); err != nil {
			if now.Sub(st.sessions[string(HashToken(tok2))].created) < 12*time.Hour {
				t.Fatalf("сессия оборвалась раньше срока: %v", err)
			}
			break
		}
	}
	if _, err := s.Session(ctx, tok2); !errors.Is(err, ErrNoSession) {
		t.Fatal("сессия живёт дольше 12 ч")
	}
	tok3, _ := s.Login(ctx, "owner", "correct horse battery", "1.2.3.4")
	if err := s.Logout(ctx, tok3); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Session(ctx, tok3); !errors.Is(err, ErrNoSession) {
		t.Fatal("после выхода сессия жива")
	}
	if _, err := s.Session(ctx, "garbage"); !errors.Is(err, ErrNoSession) {
		t.Fatal("мусорный токен")
	}
}

func TestLoginLockoutAndThrottle(t *testing.T) {
	now := time.Now()
	st := newStore(t, &now)
	s := Service{Q: st, Policy: Policy{UserLimit: 3, IPLimit: 6}}
	ctx := context.Background()
	for i := 0; i < 3; i++ {
		_, _ = s.Login(ctx, "owner", "wrong password!", "10.0.0.1")
	}
	// Имя заперто: даже верный пароль даёт то же общее сообщение (с другого адреса).
	if _, err := s.Login(ctx, "owner", "correct horse battery", "10.0.0.2"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("запертое имя: %v", err)
	}
	for i := 0; i < 3; i++ {
		_, _ = s.Login(ctx, "nobody", "wrong password!", "10.0.0.1")
	}
	if _, err := s.Login(ctx, "other", "whatever!!!!", "10.0.0.1"); !errors.Is(err, ErrThrottled) {
		t.Fatalf("адрес: ожидался ErrThrottled, %v", err)
	}
	// Окно истекло (счётчик сброшен хранилищем) — вход снова возможен, успех очищает счётчик имени.
	for k := range st.fails {
		st.fails[k] = 0
	}
	if _, err := s.Login(ctx, "owner", "correct horse battery", "10.0.0.1"); err != nil {
		t.Fatal(err)
	}
}

// Неизвестное имя проверяется так же долго, как известное (dummy-хеш).
func TestUnknownUserTiming(t *testing.T) {
	now := time.Now()
	s := Service{Q: newStore(t, &now)}
	ctx := context.Background()
	measure := func(u string) time.Duration {
		st := time.Now()
		_, _ = s.Login(ctx, u, "wrong password!", "1.1.1.1")
		return time.Since(st)
	}
	known, unknown := measure("owner"), measure("nobody")
	if unknown < known/3 {
		t.Fatalf("неизвестное имя отвечает заметно быстрее: %v против %v", unknown, known)
	}
}
