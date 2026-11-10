package migtest

import (
	"context"
	"errors"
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

	// Открытая регистрация.
	nMail := len(e.mail.msgs)
	otok, err := s.RegisterOpen(ctx, " Open@Example.com ", "correct horse battery", "192.0.2.21")
	if err != nil || otok == "" {
		t.Fatal(err, otok)
	}
	if len(e.mail.msgs) != nMail+1 {
		t.Fatalf("писем confirm: %d", len(e.mail.msgs)-nMail)
	}
	ose, err := s.Session(ctx, otok)
	if err != nil || ose.Confirmed || ose.Email != "open@example.com" {
		t.Fatalf("open session: %+v %v", ose, err)
	}
	ctok := e.mail.last(t, "confirm")

	// Повторная открытая на тот же неподтверждённый — новое письмо, сессия.
	nMail = len(e.mail.msgs)
	otok2, err := s.RegisterOpen(ctx, "open@example.com", "another password 12", "192.0.2.22")
	if err != nil || otok2 == "" {
		t.Fatal(err)
	}
	if len(e.mail.msgs) != nMail+1 {
		t.Fatal("нет нового письма")
	}
	// Прежняя сессия отозвана: пароль сменил другой человек (защита от pre-hijacking).
	if _, err := s.Session(ctx, otok); err == nil {
		t.Fatal("сессия до повторной регистрации жива")
	}
	// Прежняя ссылка погашена.
	if err := s.CheckConfirm(ctx, ctok); !errors.Is(err, viewer.ErrToken) {
		t.Fatalf("старая ссылка жива: %v", err)
	}

	// Занятый подтверждённый — «успех» без сессии и без письма.
	nMail = len(e.mail.msgs)
	empty, err := s.RegisterOpen(ctx, "invited@example.com", "correct horse battery", "192.0.2.23")
	if err != nil || empty != "" {
		t.Fatalf("занятый: %q %v", empty, err)
	}
	if len(e.mail.msgs) != nMail {
		t.Fatal("письмо на занятый подтверждённый")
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

	// Подтверждение — только из действующей сессии этого же аккаунта; иначе ссылка не гасится.
	if err := s.ConfirmEmail(ctx, ctok, ""); !errors.Is(err, viewer.ErrNoSession) {
		t.Fatalf("без сессии: %v", err)
	}
	if err := s.ConfirmEmail(ctx, ctok, otok); !errors.Is(err, viewer.ErrNoSession) {
		t.Fatalf("отозванная сессия: %v", err)
	}
	if err := s.ConfirmEmail(ctx, ctok, stok); !errors.Is(err, viewer.ErrConfirmOwner) {
		t.Fatalf("сессия другого аккаунта: %v", err)
	}
	if err := s.CheckConfirm(ctx, ctok); err != nil {
		t.Fatalf("ссылка погашена отказом: %v", err)
	}
	// Вторая сессия того же аккаунта: после подтверждения остаётся только подтвердившая.
	other, err := s.Login(ctx, "open@example.com", "another password 12", "192.0.2.26")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.ConfirmEmail(ctx, ctok, otok2); err != nil {
		t.Fatal(err)
	}
	se2, err := s.Session(ctx, otok2)
	if err != nil || !se2.Confirmed {
		t.Fatalf("после confirm: %+v %v", se2, err)
	}
	if _, err := s.Session(ctx, other); err == nil {
		t.Fatal("другая сессия пережила подтверждение")
	}
	if err := s.ConfirmEmail(ctx, ctok, otok2); !errors.Is(err, viewer.ErrToken) {
		t.Fatalf("повтор confirm: %v", err)
	}

	// Захват незавершённой регистрации: посторонний перезаписывает пароль после жертвы, жертва
	// открывает пришедшую ссылку. Её сессия отозвана — подтверждение требует входа, а пароль
	// постороннего она не знает: адрес с чужим паролем не подтверждается.
	vtok, err := s.RegisterOpen(ctx, "victim@example.com", "victim password 12", "192.0.2.30")
	if err != nil || vtok == "" {
		t.Fatal(err)
	}
	atok, err := s.RegisterOpen(ctx, "victim@example.com", "attacker password", "192.0.2.31")
	if err != nil || atok == "" {
		t.Fatal(err)
	}
	vlink := e.mail.last(t, "confirm")
	if err := s.ConfirmEmail(ctx, vlink, vtok); !errors.Is(err, viewer.ErrNoSession) {
		t.Fatalf("жертва подтвердила чужой пароль: %v", err)
	}
	if _, err := s.Login(ctx, "victim@example.com", "victim password 12", "192.0.2.30"); !errors.Is(err, viewer.ErrInvalid) {
		t.Fatalf("старый пароль жертвы: %v", err)
	}
	if ase, err := s.Session(ctx, atok); err != nil || ase.Confirmed {
		t.Fatalf("аккаунт подтверждён с паролем постороннего: %+v %v", ase, err)
	}
	// Лимит перезаписи на адрес: сверх ConfirmLimit пароль не меняется и письма нет.
	nMail = len(e.mail.msgs)
	for i := 0; i < 5; i++ {
		if _, err := s.RegisterOpen(ctx, "victim@example.com", "attacker password 2", "192.0.2.32"); err != nil {
			t.Fatal(err)
		}
	}
	if got := len(e.mail.msgs) - nMail; got > 2 {
		t.Fatalf("писем сверх лимита: %d", got)
	}
	if _, err := s.Login(ctx, "victim@example.com", "attacker password 2", "192.0.2.33"); err != nil {
		t.Fatalf("пароль в пределах лимита: %v", err)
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
