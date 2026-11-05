// Package mail — отправка служебных писем (приглашения, подтверждение email, сброс пароля; ADR 0014/0018).
// Sender — интерфейс; реализации: SMTP (production/staging, настройки из env) и Outbox (только dev:
// письма пишутся файлами в каталог). Содержимое писем (в нём одноразовые ссылки) в лог не пишется.
package mail

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/tls"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"mime"
	"net"
	netmail "net/mail"
	"net/smtp"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Message — простое текстовое письмо одному получателю.
type Message struct {
	To      string
	Subject string
	Text    string
}

// Sender отправляет письмо.
type Sender interface {
	Send(ctx context.Context, m Message) error
}

// ErrHeader — CR/LF или недопустимый адрес в заголовках (защита от подмены заголовков).
var ErrHeader = errors.New("mail: недопустимый адрес или тема")

// build — RFC 5322: заголовки в UTF-8 (RFC 2047), тело — base64.
func build(from string, m Message, now time.Time) ([]byte, error) {
	if strings.ContainsAny(m.To+m.Subject+from, "\r\n") {
		return nil, ErrHeader
	}
	if _, err := netmail.ParseAddress(m.To); err != nil {
		return nil, ErrHeader
	}
	fa, err := netmail.ParseAddress(from)
	if err != nil {
		return nil, ErrHeader
	}
	id := make([]byte, 16)
	_, _ = rand.Read(id)
	dom := fa.Address[strings.LastIndexByte(fa.Address, '@')+1:]
	var b bytes.Buffer
	fmt.Fprintf(&b, "From: %s\r\nTo: %s\r\nSubject: %s\r\nDate: %s\r\nMessage-ID: <%s@%s>\r\n", fa.String(), m.To,
		mime.QEncoding.Encode("utf-8", m.Subject), now.UTC().Format(time.RFC1123Z), hex.EncodeToString(id), dom)
	b.WriteString("MIME-Version: 1.0\r\nContent-Type: text/plain; charset=utf-8\r\nContent-Transfer-Encoding: base64\r\nAuto-Submitted: auto-generated\r\n\r\n")
	enc := base64.StdEncoding.EncodeToString([]byte(strings.ReplaceAll(m.Text, "\n", "\r\n")))
	for len(enc) > 76 {
		b.WriteString(enc[:76] + "\r\n")
		enc = enc[76:]
	}
	b.WriteString(enc + "\r\n")
	return b.Bytes(), nil
}

// SMTP — отправка через почтовый сервер. Порт 465 — неявный TLS, иначе обязателен STARTTLS
// (без TLS пароль и ссылки не отправляются). Пароль — только из env, в лог не пишется.
type SMTP struct {
	Addr     string // host:port
	User     string
	Password string
	From     string
	// TLS — для тестов (свой корневой сертификат); nil — системные корни.
	TLS *tls.Config
}

func (s SMTP) Send(ctx context.Context, m Message) error {
	msg, err := build(s.From, m, time.Now())
	if err != nil {
		return err
	}
	host, port, err := net.SplitHostPort(s.Addr)
	if err != nil {
		return fmt.Errorf("mail: адрес SMTP: %w", err)
	}
	tc := &tls.Config{ServerName: host, MinVersion: tls.VersionTLS12}
	if s.TLS != nil {
		tc = s.TLS.Clone()
		tc.ServerName = host
	}
	d := net.Dialer{Timeout: 15 * time.Second}
	var conn net.Conn
	if port == "465" {
		conn, err = (&tls.Dialer{NetDialer: &d, Config: tc}).DialContext(ctx, "tcp", s.Addr)
	} else {
		conn, err = d.DialContext(ctx, "tcp", s.Addr)
	}
	if err != nil {
		return fmt.Errorf("mail: соединение: %w", err)
	}
	dl := time.Now().Add(30 * time.Second)
	if t, ok := ctx.Deadline(); ok && t.Before(dl) {
		dl = t
	}
	_ = conn.SetDeadline(dl)
	c, err := smtp.NewClient(conn, host)
	if err != nil {
		conn.Close()
		return fmt.Errorf("mail: SMTP: %w", err)
	}
	defer c.Close()
	if port != "465" {
		if ok, _ := c.Extension("STARTTLS"); !ok {
			return errors.New("mail: сервер не поддерживает STARTTLS")
		}
		if err := c.StartTLS(tc); err != nil {
			return fmt.Errorf("mail: STARTTLS: %w", err)
		}
	}
	if s.User != "" {
		if err := c.Auth(smtp.PlainAuth("", s.User, s.Password, host)); err != nil {
			return errors.New("mail: SMTP: ошибка авторизации")
		}
	}
	fa, _ := netmail.ParseAddress(s.From)
	if err := c.Mail(fa.Address); err != nil {
		return fmt.Errorf("mail: MAIL FROM: %w", err)
	}
	if err := c.Rcpt(m.To); err != nil {
		return fmt.Errorf("mail: RCPT TO: %w", err)
	}
	w, err := c.Data()
	if err != nil {
		return fmt.Errorf("mail: DATA: %w", err)
	}
	if _, err := w.Write(msg); err != nil {
		return fmt.Errorf("mail: DATA: %w", err)
	}
	if err := w.Close(); err != nil {
		return fmt.Errorf("mail: DATA: %w", err)
	}
	return c.Quit()
}

// Outbox — только для dev: письмо сохраняется файлом <время>-<случайное>.eml (0600) в Dir.
// Конфигурация запрещает Outbox вне APP_ENV=dev.
type Outbox struct {
	Dir  string
	From string
}

func (o Outbox) Send(_ context.Context, m Message) error {
	msg, err := build(o.From, m, time.Now())
	if err != nil {
		return err
	}
	if err := os.MkdirAll(o.Dir, 0o700); err != nil {
		return fmt.Errorf("mail: outbox: %w", err)
	}
	r := make([]byte, 4)
	_, _ = rand.Read(r)
	name := filepath.Join(o.Dir, time.Now().UTC().Format("20060102T150405.000000000")+"-"+hex.EncodeToString(r)+".eml")
	if err := os.WriteFile(name, msg, 0o600); err != nil {
		return fmt.Errorf("mail: outbox: %w", err)
	}
	return nil
}

// Config — настройки отправки (из internal/config).
type Config struct {
	Kind     string // "" | smtp | outbox
	From     string
	Outbox   string
	Addr     string
	User     string
	Password string
}

// New — отправитель по настройкам; nil — почта выключена.
func New(c Config) Sender {
	switch c.Kind {
	case "smtp":
		return SMTP{Addr: c.Addr, User: c.User, Password: c.Password, From: c.From}
	case "outbox":
		return Outbox{Dir: c.Outbox, From: c.From}
	}
	return nil
}
