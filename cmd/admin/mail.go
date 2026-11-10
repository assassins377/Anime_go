package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"time"

	"goanime/internal/mail"
)

// mail-test <адрес> — отправка одного служебного письма через тот же путь, что и приложение
// (mail.SMTP / APP_MAIL*). Не создаёт зрителей и не ходит в БД. Пароль в вывод не попадает.
func mailTest(args []string) error {
	if len(args) != 1 {
		return errors.New("usage: admin mail-test <адрес>")
	}
	to := args[0]
	if os.Getenv("APP_MAIL") != "smtp" {
		return errors.New("mail-test: APP_MAIL должен быть smtp")
	}
	from := os.Getenv("APP_MAIL_FROM")
	addr := os.Getenv("APP_SMTP_ADDR")
	user := os.Getenv("APP_SMTP_USER")
	pass := os.Getenv("APP_SMTP_PASSWORD")
	if from == "" || addr == "" || user == "" || pass == "" {
		return errors.New("mail-test: задайте APP_MAIL_FROM, APP_SMTP_ADDR, APP_SMTP_USER, APP_SMTP_PASSWORD")
	}
	s := mail.SMTP{Addr: addr, User: user, Password: pass, From: from}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := s.Send(ctx, mail.Message{
		To:      to,
		Subject: "Hentaiplus: проверка SMTP",
		Text:    "Это проверка исходящей почты сайта. Если письмо дошло, SMTP настроен.\n",
	}); err != nil {
		return fmt.Errorf("mail-test: %w", err)
	}
	fmt.Println("mail-test: письмо принято SMTP")
	return nil
}
