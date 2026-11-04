package migtest

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"goanime/internal/db"
	"goanime/internal/mail"
	"goanime/internal/viewer"
)

// capture — отправитель писем в памяти.
type capture struct {
	mu   sync.Mutex
	msgs []mail.Message
}

func (c *capture) Send(_ context.Context, m mail.Message) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.msgs = append(c.msgs, m)
	return nil
}

func (c *capture) last(t *testing.T, kind string) string {
	t.Helper()
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.msgs) == 0 {
		t.Fatalf("нет письма %s", kind)
	}
	m := regexp.MustCompile(`\?t=([A-Za-z0-9_-]{43})`).FindStringSubmatch(c.msgs[len(c.msgs)-1].Text)
	if m == nil {
		t.Fatalf("в письме %s нет ссылки", kind)
	}
	return m[1]
}

type viewerEnv struct {
	mig, app *pgxpool.Pool
	svc      viewer.Service
	mail     *capture
}

func newViewerEnv(t *testing.T) viewerEnv {
	t.Helper()
	ctx := context.Background()
	url := migratedAsOwner(t)
	mig, err := pgxpool.New(ctx, asRole(t, url, migratorRole))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(mig.Close)
	app, err := pgxpool.New(ctx, asRole(t, url, appRole)+"&pool_max_conns=30")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(app.Close)
	c := &capture{}
	return viewerEnv{mig: mig, app: app, mail: c, svc: viewer.Service{DB: app, Mail: c, BaseURL: "https://hp.example", SyncMail: true, Policy: viewer.Policy{ResetLimit: 10}}}
}

// TestViewerAccountsAsAppRole — полный цикл под рантайм-ролью: приглашение, регистрация, повтор и истечение
// ссылки, вход, сброс без раскрытия адреса, смена пароля с ротацией, блокировка, IDOR.
func TestViewerAccountsAsAppRole(t *testing.T) {
	ctx := context.Background()
	e := newViewerEnv(t)
	s := e.svc
	admin := viewer.Actor{Name: "owner", IP: "127.0.0.1"}
	inv, err := s.CreateInvite(ctx, admin, " Tester@Example.com ")
	if err != nil || !inv.Sent {
		t.Fatal(err, inv.Sent)
	}
	tok := e.mail.last(t, "invite")
	if inv.Link != "https://hp.example/account/invite?t="+tok {
		t.Fatalf("ссылка: %s", inv.Link)
	}
	// В БД — только хеш токена.
	var raw int
	if err := e.mig.QueryRow(ctx, `SELECT count(*) FROM viewer_invites WHERE encode(token_hash,'escape') LIKE '%'||$1||'%'`, tok).Scan(&raw); err != nil || raw != 0 {
		t.Fatalf("токен в БД открытым текстом: %d %v", raw, err)
	}
	if email, err := s.InviteEmail(ctx, tok); err != nil || email != "tester@example.com" {
		t.Fatalf("приглашение: %q %v", email, err)
	}
	if _, err := s.Register(ctx, tok, "short", "192.0.2.1"); !errors.Is(err, viewer.ErrPassword) {
		t.Fatalf("короткий пароль: %v", err)
	}
	// Истёкшее приглашение (часы сервиса после срока).
	late := s
	late.Now = func() time.Time { return time.Now().Add(8 * 24 * time.Hour) }
	if _, err := late.Register(ctx, tok, "correct horse battery", "192.0.2.1"); !errors.Is(err, viewer.ErrToken) {
		t.Fatalf("истёкшее приглашение: %v", err)
	}
	stok, err := s.Register(ctx, tok, "correct horse battery", "192.0.2.1")
	if err != nil {
		t.Fatal(err)
	}
	// Повтор ссылки.
	if _, err := s.Register(ctx, tok, "correct horse battery", "192.0.2.1"); !errors.Is(err, viewer.ErrToken) {
		t.Fatalf("повтор приглашения: %v", err)
	}
	se, err := s.Session(ctx, stok)
	if err != nil || se.Email != "tester@example.com" {
		t.Fatal(se, err)
	}
	// Повторное приглашение на зарегистрированный адрес — отказ.
	if _, err := s.CreateInvite(ctx, admin, "tester@example.com"); !errors.Is(err, viewer.ErrExists) {
		t.Fatalf("приглашение на занятый адрес: %v", err)
	}
	// Вход: неизвестный адрес и неверный пароль — одна ошибка.
	if _, err := s.Login(ctx, "nobody@example.com", "correct horse battery", "192.0.2.2"); !errors.Is(err, viewer.ErrInvalid) {
		t.Fatal(err)
	}
	if _, err := s.Login(ctx, "tester@example.com", "wrong password!!", "192.0.2.2"); !errors.Is(err, viewer.ErrInvalid) {
		t.Fatal(err)
	}
	ltok, err := s.Login(ctx, "TESTER@example.com", "correct horse battery", "192.0.2.2")
	if err != nil {
		t.Fatal(err)
	}
	// Сброс: письмо только существующему адресу, ответ одинаковый.
	n0 := len(e.mail.msgs)
	if err := s.RequestReset(ctx, "nobody@example.com", "192.0.2.3"); err != nil || len(e.mail.msgs) != n0 {
		t.Fatalf("сброс неизвестного: %v, писем %d", err, len(e.mail.msgs)-n0)
	}
	if err := s.RequestReset(ctx, "tester@example.com", "192.0.2.3"); err != nil || len(e.mail.msgs) != n0+1 {
		t.Fatalf("сброс: %v", err)
	}
	r1 := e.mail.last(t, "reset")
	if err := s.RequestReset(ctx, "tester@example.com", "192.0.2.3"); err != nil {
		t.Fatal(err)
	}
	r2 := e.mail.last(t, "reset")
	// Новая ссылка гасит прежнюю.
	if err := s.CheckReset(ctx, r1); !errors.Is(err, viewer.ErrToken) {
		t.Fatalf("прежняя ссылка сброса жива: %v", err)
	}
	// Истёкшая ссылка.
	if _, err := e.mig.Exec(ctx, `UPDATE viewer_password_resets SET expires_at = created_at + interval '1 microsecond' WHERE used_at IS NULL`); err != nil {
		t.Fatal(err)
	}
	if err := s.ResetPassword(ctx, r2, "brand new password", "192.0.2.3"); !errors.Is(err, viewer.ErrToken) {
		t.Fatalf("истёкшая ссылка сброса: %v", err)
	}
	_ = s.RequestReset(ctx, "tester@example.com", "192.0.2.3")
	r3 := e.mail.last(t, "reset")
	if err := s.ResetPassword(ctx, r3, "brand new password", "192.0.2.3"); err != nil {
		t.Fatal(err)
	}
	if err := s.ResetPassword(ctx, r3, "another new password", "192.0.2.3"); !errors.Is(err, viewer.ErrToken) {
		t.Fatalf("повтор ссылки сброса: %v", err)
	}
	// Сброс отзывает все сессии.
	for _, tk := range []string{stok, ltok} {
		if _, err := s.Session(ctx, tk); !errors.Is(err, viewer.ErrNoSession) {
			t.Fatalf("сессия после сброса: %v", err)
		}
	}
	tok2, err := s.Login(ctx, "tester@example.com", "brand new password", "192.0.2.4")
	if err != nil {
		t.Fatal(err)
	}
	// Смена пароля: ротация.
	tok3, err := s.ChangePassword(ctx, tok2, "brand new password", "third new password")
	if err != nil || tok3 == tok2 {
		t.Fatal(err)
	}
	if _, err := s.Session(ctx, tok2); !errors.Is(err, viewer.ErrNoSession) {
		t.Fatal("старая сессия после смены пароля жива")
	}

	// IDOR: второй зритель не влияет на первого — ссылка сброса привязана к своему аккаунту,
	// смена пароля меняет только свой.
	_, _ = s.CreateInvite(ctx, admin, "other@example.com")
	otok, err := s.Register(ctx, e.mail.last(t, "invite"), "other password 123", "192.0.2.5")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.ChangePassword(ctx, otok, "third new password", "hijack password 1"); !errors.Is(err, viewer.ErrInvalid) {
		t.Fatalf("смена чужим паролем: %v", err)
	}
	if _, err := s.Login(ctx, "tester@example.com", "third new password", "192.0.2.6"); err != nil {
		t.Fatalf("пароль первого зрителя изменился: %v", err)
	}

	// Блокировка администратором: сессии отзываются, вход невозможен; журнал.
	var uid int64
	if err := e.app.QueryRow(ctx, `SELECT id FROM viewer_users WHERE email = 'tester@example.com'`).Scan(&uid); err != nil {
		t.Fatal(err)
	}
	if err := s.SetDisabled(ctx, admin, uid, true); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Session(ctx, tok3); !errors.Is(err, viewer.ErrNoSession) {
		t.Fatal("сессия заблокированного жива")
	}
	if _, err := s.Login(ctx, "tester@example.com", "third new password", "192.0.2.7"); !errors.Is(err, viewer.ErrInvalid) {
		t.Fatal("заблокированный вошёл")
	}
	if err := s.SetDisabled(ctx, admin, 99999, true); !errors.Is(err, viewer.ErrNotFound) {
		t.Fatalf("чужой id: %v", err)
	}
	var actions []string
	rows, _ := e.mig.Query(ctx, `SELECT action FROM admin_audit_log WHERE object_type = 'viewer' ORDER BY id`)
	for rows.Next() {
		var a string
		_ = rows.Scan(&a)
		actions = append(actions, a)
	}
	if fmt.Sprint(actions) != "[viewer.invite viewer.invite viewer.disable]" {
		t.Fatalf("журнал: %v", actions)
	}
	// Рантайм-роль не удаляет зрителей и не меняет адрес.
	if _, err := e.app.Exec(ctx, `DELETE FROM viewer_users`); err == nil {
		t.Fatal("goanime_app удалил зрителей")
	}
	if _, err := e.app.Exec(ctx, `UPDATE viewer_users SET email = 'x@example.com'`); err == nil {
		t.Fatal("goanime_app сменил адрес")
	}
	// Уборка CLI под мигратором.
	if _, err := db.New(e.mig).DeleteStaleViewerSessions(ctx); err != nil {
		t.Fatal(err)
	}
}

// TestViewerConcurrency — одна ссылка приглашения при 20 одновременных регистрациях даёт ровно один
// аккаунт; 50 одновременных неверных входов на один адрес проверяют настоящий хеш не больше лимита.
func TestViewerConcurrency(t *testing.T) {
	ctx := context.Background()
	e := newViewerEnv(t)
	s := e.svc
	s.Policy = viewer.Policy{FormLimit: 1000, IPLimit: 1000, EmailLimit: 5}
	if _, err := s.CreateInvite(ctx, viewer.Actor{Name: "owner"}, "race@example.com"); err != nil {
		t.Fatal(err)
	}
	tok := e.mail.last(t, "invite")
	var ok, bad atomic.Int32
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			_, err := s.Register(ctx, tok, "correct horse battery", fmt.Sprintf("198.51.100.%d", i))
			switch {
			case err == nil:
				ok.Add(1)
			case errors.Is(err, viewer.ErrToken):
				bad.Add(1)
			default:
				t.Errorf("регистрация %d: %v", i, err)
			}
		}(i)
	}
	close(start)
	wg.Wait()
	var users int
	_ = e.mig.QueryRow(ctx, `SELECT count(*) FROM viewer_users`).Scan(&users)
	if ok.Load() != 1 || users != 1 {
		t.Fatalf("регистраций по одной ссылке: %d (аккаунтов %d, отказов %d)", ok.Load(), users, bad.Load())
	}

	var real atomic.Int32
	h := ""
	_ = e.mig.QueryRow(ctx, `SELECT password_hash FROM viewer_users`).Scan(&h)
	s.Verify = func(pw, enc string) (bool, error) {
		if enc == h {
			real.Add(1)
		}
		time.Sleep(20 * time.Millisecond)
		return false, nil
	}
	start = make(chan struct{})
	for i := 0; i < 50; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			if _, err := s.Login(ctx, "race@example.com", "wrong password!!", fmt.Sprintf("203.0.113.%d", i)); !errors.Is(err, viewer.ErrInvalid) {
				t.Errorf("вход %d: %v", i, err)
			}
		}(i)
	}
	close(start)
	wg.Wait()
	if n := real.Load(); n == 0 || n > 5 {
		t.Fatalf("проверено настоящих хешей %d из 50, лимит 5", n)
	}
	// Лимит по IP для форм: 11-я регистрация с одного адреса — 429.
	s2 := e.svc
	var last error
	for i := 0; i < 11; i++ {
		_, last = s2.Register(ctx, "x", "correct horse battery", "192.0.2.200")
	}
	if !errors.Is(last, viewer.ErrThrottled) {
		t.Fatalf("лимит регистраций с IP: %v", last)
	}
}
