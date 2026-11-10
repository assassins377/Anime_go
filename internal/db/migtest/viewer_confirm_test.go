package migtest

import (
	"context"
	"errors"
	"strings"
	"testing"

	"goanime/internal/viewer"
)

// TestViewerEmailConfirmAsAppRole — открытая регистрация, подтверждение, resend без перечисления,
// неподтверждённый не «confirmed» в сессии; приглашение сразу подтверждает (ADR 0018).
func TestViewerEmailConfirmAsAppRole(t *testing.T) {
	ctx := context.Background()
	e := newViewerEnv(t)
	s := e.svc
	admin := viewer.Actor{Name: "owner", IP: "127.0.0.1"}

	// Приглашение → сразу confirmed.
	inv, err := s.CreateInvite(ctx, admin, "invited@example.com")
	if err != nil {
		t.Fatal(err)
	}
	tok := e.mail.last(t, "invite")
	_ = inv
	stok, err := s.Register(ctx, tok, "correct horse battery", "192.0.2.20")
	if err != nil {
		t.Fatal(err)
	}
	se, err := s.Session(ctx, stok)
	if err != nil || !se.Confirmed || se.Email != "invited@example.com" {
		t.Fatalf("invite session: %+v %v", se, err)
	}

	// Открытая регистрация: сессии нет (одинаковый ответ с занятым адресом).
	nMail := len(e.mail.msgs)
	otok, err := s.RegisterOpen(ctx, " Open@Example.com ", "correct horse battery", "192.0.2.21")
	if err != nil || otok != "" {
		t.Fatal(err, otok)
	}
	if len(e.mail.msgs) != nMail+1 {
		t.Fatalf("писем confirm: %d", len(e.mail.msgs)-nMail)
	}
	// Вход неподтверждённого ещё разрешён (не путь регистрации) — так проверяем отзыв сессий.
	otok, err = s.Login(ctx, "open@example.com", "correct horse battery", "192.0.2.21")
	if err != nil {
		t.Fatal(err)
	}
	ose, err := s.Session(ctx, otok)
	if err != nil || ose.Confirmed || ose.Email != "open@example.com" {
		t.Fatalf("open session: %+v %v", ose, err)
	}
	ctok := e.mail.last(t, "confirm")

	// Повторная открытая на тот же неподтверждённый — новое письмо, снова без сессии.
	nMail = len(e.mail.msgs)
	otok2, err := s.RegisterOpen(ctx, "open@example.com", "another password 12", "192.0.2.22")
	if err != nil || otok2 != "" {
		t.Fatal(err, otok2)
	}
	if len(e.mail.msgs) != nMail+1 {
		t.Fatal("нет нового письма")
	}
	// Прежняя сессия отозвана: пароль сменил другой человек (защита от pre-hijacking).
	if _, err := s.Session(ctx, otok); err == nil {
		t.Fatal("сессия до повторной регистрации жива")
	}
	otok2, err = s.Login(ctx, "open@example.com", "another password 12", "192.0.2.22")
	if err != nil {
		t.Fatal(err)
	}
	// Прежняя ссылка погашена.
	if err := s.CheckConfirm(ctx, ctok); !errors.Is(err, viewer.ErrToken) {
		t.Fatalf("старая ссылка жива: %v", err)
	}

	// Занятый подтверждённый — «успех» без сессии; владельцу уходит уведомление без ссылки.
	nMail = len(e.mail.msgs)
	empty, err := s.RegisterOpen(ctx, "invited@example.com", "correct horse battery", "192.0.2.23")
	if err != nil || empty != "" {
		t.Fatalf("занятый: %q %v", empty, err)
	}
	if len(e.mail.msgs) != nMail+1 {
		t.Fatal("нет уведомления владельцу")
	}
	notice := e.mail.msgs[len(e.mail.msgs)-1]
	if strings.Contains(notice.Text, "?t=") || !strings.Contains(notice.Subject, "Попытка регистрации") {
		t.Fatalf("уведомление: %+v", notice)
	}

	// Resend без перечисления.
	nMail = len(e.mail.msgs)
	if err := s.RequestConfirm(ctx, "nobody@example.com", "192.0.2.24"); err != nil {
		t.Fatal(err)
	}
	if err := s.RequestConfirm(ctx, "invited@example.com", "192.0.2.24"); err != nil {
		t.Fatal(err)
	}
	if len(e.mail.msgs) != nMail {
		t.Fatal("письмо неизвестному/подтверждённому")
	}
	if err := s.RequestConfirm(ctx, "open@example.com", "192.0.2.24"); err != nil {
		t.Fatal(err)
	}
	if len(e.mail.msgs) != nMail+1 {
		t.Fatal("нет resend")
	}
	ctok = e.mail.last(t, "confirm")

	// Подтверждение.
	stok2, err := s.ConfirmEmail(ctx, ctok)
	if err != nil {
		t.Fatal(err)
	}
	se2, err := s.Session(ctx, stok2)
	if err != nil || !se2.Confirmed {
		t.Fatalf("после confirm: %+v %v", se2, err)
	}
	if _, err := s.ConfirmEmail(ctx, ctok); !errors.Is(err, viewer.ErrToken) {
		t.Fatalf("повтор confirm: %v", err)
	}
	// Сессии до подтверждения не наследуют подтверждённый доступ.
	if _, err := s.Session(ctx, otok2); err == nil {
		t.Fatal("сессия до подтверждения жива")
	}

	// Без Mail — ErrMail.
	s2 := s
	s2.Mail = nil
	if _, err := s2.RegisterOpen(ctx, "nomail@example.com", "correct horse battery", "192.0.2.25"); !errors.Is(err, viewer.ErrMail) {
		t.Fatalf("без почты: %v", err)
	}

	// Миграция: колонка и права.
	var confirmed int
	if err := e.app.QueryRow(ctx, `SELECT count(*) FROM viewer_users WHERE email_confirmed_at IS NOT NULL`).Scan(&confirmed); err != nil {
		t.Fatal(err)
	}
	if confirmed < 2 {
		t.Fatalf("confirmed rows: %d", confirmed)
	}
}
