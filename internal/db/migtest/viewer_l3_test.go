package migtest

import (
	"context"
	"errors"
	"testing"

	"goanime/internal/viewer"
)

// TestViewerAccountL3AsAppRole — никнейм и свои сессии под рантайм-ролью (ADR 0016): уникальность
// без регистра, метка устройства без полного UA, завершение одной/остальных/всех, IDOR по номеру сессии.
func TestViewerAccountL3AsAppRole(t *testing.T) {
	ctx := context.Background()
	e := newViewerEnv(t)
	s := e.svc
	admin := viewer.Actor{Name: "owner", IP: "127.0.0.1"}
	reg := func(email string) string {
		t.Helper()
		if _, err := s.CreateInvite(ctx, admin, email); err != nil {
			t.Fatal(err)
		}
		tok, err := s.Register(viewer.WithDevice(ctx, "Mozilla/5.0 (X11; Linux x86_64; rv:140.0) Gecko/20100101 Firefox/140.0"), e.mail.last(t, "invite"), "correct horse battery", "192.0.2.10")
		if err != nil {
			t.Fatal(err)
		}
		return tok
	}
	a1 := reg("l3a@example.com")
	b1 := reg("l3b@example.com")
	login := func(email, ua string) string {
		t.Helper()
		tok, err := s.Login(viewer.WithDevice(ctx, ua), email, "correct horse battery", "192.0.2.11")
		if err != nil {
			t.Fatal(err)
		}
		return tok
	}
	a2 := login("l3a@example.com", "Mozilla/5.0 (iPhone; CPU iPhone OS 18_0 like Mac OS X) AppleWebKit/605.1.15 Version/18.0 Mobile/15E148 Safari/604.1")
	a3 := login("l3a@example.com", "")

	// Никнейм.
	if n, err := s.SetNickname(ctx, a1, " Neko_Fan "); err != nil || n != "Neko_Fan" {
		t.Fatal(n, err)
	}
	if _, err := s.SetNickname(ctx, b1, "neko_fan"); !errors.Is(err, viewer.ErrNicknameTaken) {
		t.Fatalf("занятый без регистра: %v", err)
	}
	for _, bad := range []string{"ab", "Admin", "a b c", "Nyaша", "<b>x</b>"} {
		if _, err := s.SetNickname(ctx, b1, bad); !errors.Is(err, viewer.ErrNickname) {
			t.Fatalf("%q: %v", bad, err)
		}
	}
	if _, err := s.SetNickname(ctx, b1, "Кицунэ"); err != nil {
		t.Fatal(err)
	}
	if se, _ := s.Session(ctx, a2); se.Nickname != "Neko_Fan" {
		t.Fatalf("никнейм в сессии: %q", se.Nickname)
	}
	if _, err := s.SetNickname(ctx, "bad", "x"); !errors.Is(err, viewer.ErrNoSession) {
		t.Fatal(err)
	}
	// Метки устройств; полного UA в БД нет.
	list, err := s.Sessions(ctx, a1)
	if err != nil || len(list) != 3 {
		t.Fatalf("список: %d %v", len(list), err)
	}
	devs := map[string]bool{}
	var cur int
	for _, r := range list {
		devs[r.Device] = true
		if r.Current {
			cur++
		}
	}
	if !devs["Firefox · Linux"] || !devs["Safari · iPhone"] || !devs[""] || cur != 1 {
		t.Fatalf("устройства: %v текущих %d", devs, cur)
	}
	var ua int
	_ = e.mig.QueryRow(ctx, `SELECT count(*) FROM viewer_sessions WHERE device LIKE '%Mozilla%' OR device LIKE '%Gecko%'`).Scan(&ua)
	if ua != 0 {
		t.Fatal("полный User-Agent в БД")
	}
	id := func(tok string) int64 {
		t.Helper()
		se, err := s.Session(ctx, tok)
		if err != nil {
			t.Fatal(err)
		}
		return se.ID
	}
	// IDOR: B не может завершить сессию A; несуществующий номер — тот же ответ.
	for _, n := range []int64{id(a2), 0, -5, 1 << 50} {
		if _, err := s.RevokeSession(ctx, b1, n); !errors.Is(err, viewer.ErrNotFound) {
			t.Fatalf("чужая/несуществующая %d: %v", n, err)
		}
	}
	if _, err := s.Session(ctx, a2); err != nil {
		t.Fatal("сессия A завершена чужим запросом")
	}
	// Своя другая.
	if c, err := s.RevokeSession(ctx, a1, id(a2)); err != nil || c {
		t.Fatal(c, err)
	}
	if _, err := s.Session(ctx, a2); !errors.Is(err, viewer.ErrNoSession) {
		t.Fatal("a2 жива")
	}
	if _, err := s.RevokeSession(ctx, a1, id(a3)+0); err != nil {
		t.Fatal(err)
	}
	a4 := login("l3a@example.com", "Chrome/130.0 Windows")
	a5 := login("l3a@example.com", "Chrome/130.0 Android")
	if n, err := s.RevokeOtherSessions(ctx, a1); err != nil || n != 2 {
		t.Fatalf("остальные: %d %v", n, err)
	}
	for _, tk := range []string{a4, a5} {
		if _, err := s.Session(ctx, tk); !errors.Is(err, viewer.ErrNoSession) {
			t.Fatal("сессия жива после «завершить остальные»")
		}
	}
	if _, err := s.Session(ctx, a1); err != nil {
		t.Fatal("текущая завершена")
	}
	// Завершение текущей своей — current=true.
	a6 := login("l3a@example.com", "x")
	if c, err := s.RevokeSession(ctx, a6, id(a6)); err != nil || !c {
		t.Fatal(c, err)
	}
	// Выход везде — только свои.
	if n, err := s.LogoutAll(ctx, a1); err != nil || n != 1 {
		t.Fatalf("везде: %d %v", n, err)
	}
	if _, err := s.Session(ctx, a1); !errors.Is(err, viewer.ErrNoSession) {
		t.Fatal("a1 жива")
	}
	if _, err := s.Session(ctx, b1); err != nil {
		t.Fatal("выход везде задел B")
	}
	// Рантайм-роль не может менять владельца или номер сессии.
	if _, err := e.app.Exec(ctx, `UPDATE viewer_sessions SET user_id = user_id`); err == nil {
		t.Fatal("UPDATE user_id разрешён app")
	}
	if _, err := e.app.Exec(ctx, `UPDATE viewer_users SET email = email`); err == nil {
		t.Fatal("UPDATE email разрешён app")
	}
	// Уникальность и CHECK на уровне БД.
	if _, err := e.mig.Exec(ctx, `UPDATE viewer_users SET nickname = ' x ' WHERE email = 'l3b@example.com'`); err == nil {
		t.Fatal("CHECK никнейма")
	}
}
