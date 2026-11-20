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
	"net/textproto"
	"os"
	"path/filepath"
	"strings"
	"time"

	"goanime/internal/logsafe"
)

// Message — письмо одному получателю. HTML — необязательная часть multipart/alternative;
// ReplyTo — необязательный заголовок Reply-To.
type Message struct {
	To      string
	Subject string
	Text    string
	HTML    string
	ReplyTo string
	// ListUnsubscribe — абсолютный URL однокликовой отписки (RFC 2369 / 8058).
	// Если задан, добавляются заголовки List-Unsubscribe и List-Unsubscribe-Post.
	ListUnsubscribe string
}

// Sender отправляет письмо.
type Sender interface {
	Send(ctx context.Context, m Message) error
}

// ErrHeader — CR/LF или недопустимый адрес в заголовках (защита от подмены заголовков).
var ErrHeader = errors.New("mail: недопустимый адрес или тема")

// SendError — ошибка отправки без адресов (L3 O2, ADR 0028): этап, код ответа SMTP и текст, из
// которого удалены адрес получателя, отправителя и всё похожее на email. Исходную ошибку не
// раскрывает (Unwrap нет): ответ сервера («550 <адрес>: …») не уходит в журнал даже через %+v.
type SendError struct {
	Stage string // connect, starttls, auth, mail, rcpt, data, quit
	Code  int    // код ответа SMTP, 0 — не ответ сервера
	Msg   string
}

func (e *SendError) Error() string {
	if e.Code != 0 {
		return fmt.Sprintf("mail: %s: %d %s", e.Stage, e.Code, e.Msg)
	}
	return fmt.Sprintf("mail: %s: %s", e.Stage, e.Msg)
}

// safe — ошибка этапа без адресов; addrs — известные адреса письма (на случай, если похожее на
// email выражение их не узнает).
func safe(stage string, err error, addrs ...string) error {
	if err == nil {
		return nil
	}
	e := &SendError{Stage: stage, Msg: err.Error()}
	var tp *textproto.Error
	if errors.As(err, &tp) {
		e.Code, e.Msg = tp.Code, tp.Msg
	}
	for _, a := range addrs {
		if a != "" {
			e.Msg = strings.ReplaceAll(e.Msg, a, logsafe.Redacted)
		}
	}
	e.Msg = logsafe.Scrub(e.Msg)
	return e
}

// build — RFC 5322: заголовки в UTF-8 (RFC 2047), тело — base64; при HTML — multipart/alternative.
func build(from string, m Message, now time.Time) ([]byte, error) {
	if strings.ContainsAny(m.To+m.Subject+from+m.ReplyTo+m.ListUnsubscribe, "\r\n") {
		return nil, ErrHeader
	}
	if _, err := netmail.ParseAddress(m.To); err != nil {
		return nil, ErrHeader
	}
	fa, err := netmail.ParseAddress(from)
	if err != nil {
		return nil, ErrHeader
	}
	var ra *netmail.Address
	if m.ReplyTo != "" {
		ra, err = netmail.ParseAddress(m.ReplyTo)
		if err != nil {
			return nil, ErrHeader
		}
	}
	id := make([]byte, 16)
	_, _ = rand.Read(id)
	dom := fa.Address[strings.LastIndexByte(fa.Address, '@')+1:]
	var b bytes.Buffer
	fmt.Fprintf(&b, "From: %s\r\nTo: %s\r\nSubject: %s\r\nDate: %s\r\nMessage-ID: <%s@%s>\r\n", fa.String(), m.To,
		mime.QEncoding.Encode("utf-8", m.Subject), now.UTC().Format(time.RFC1123Z), hex.EncodeToString(id), dom)
	if ra != nil {
		fmt.Fprintf(&b, "Reply-To: %s\r\n", ra.String())
	}
	if u := strings.TrimSpace(m.ListUnsubscribe); u != "" {
		if !strings.HasPrefix(u, "https://") && !strings.HasPrefix(u, "http://") {
			return nil, ErrHeader
		}
		fmt.Fprintf(&b, "List-Unsubscribe: <%s>\r\nList-Unsubscribe-Post: List-Unsubscribe=One-Click\r\n", u)
	}
	b.WriteString("MIME-Version: 1.0\r\n")
	if m.ReplyTo == "" {
		b.WriteString("Auto-Submitted: auto-generated\r\n")
	}
	if m.HTML == "" {
		b.WriteString("Content-Type: text/plain; charset=utf-8\r\nContent-Transfer-Encoding: base64\r\n\r\n")
		writeB64(&b, m.Text)
		return b.Bytes(), nil
	}
	bound := "=_ga_" + hex.EncodeToString(id[:8])
	fmt.Fprintf(&b, "Content-Type: multipart/alternative; boundary=\"%s\"\r\n\r\n", bound)
	fmt.Fprintf(&b, "--%s\r\nContent-Type: text/plain; charset=utf-8\r\nContent-Transfer-Encoding: base64\r\n\r\n", bound)
	writeB64(&b, m.Text)
	fmt.Fprintf(&b, "--%s\r\nContent-Type: text/html; charset=utf-8\r\nContent-Transfer-Encoding: base64\r\n\r\n", bound)
	writeB64(&b, m.HTML)
	fmt.Fprintf(&b, "--%s--\r\n", bound)
	return b.Bytes(), nil
}

func writeB64(b *bytes.Buffer, s string) {
	enc := base64.StdEncoding.EncodeToString([]byte(strings.ReplaceAll(s, "\n", "\r\n")))
	for len(enc) > 76 {
		b.WriteString(enc[:76] + "\r\n")
		enc = enc[76:]
	}
	b.WriteString(enc + "\r\n")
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
	fa, err := netmail.ParseAddress(s.From)
	if err != nil {
		return ErrHeader
	}
	ad := []string{m.To, fa.Address}
	msg, err := build(s.From, m, time.Now())
	if err != nil {
		return err
	}
	host, port, err := net.SplitHostPort(s.Addr)
	if err != nil {
		return safe("config", err)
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
		return safe("connect", err)
	}
	dl := time.Now().Add(30 * time.Second)
	if t, ok := ctx.Deadline(); ok && t.Before(dl) {
		dl = t
	}
	_ = conn.SetDeadline(dl)
	c, err := smtp.NewClient(conn, host)
	if err != nil {
		conn.Close()
		return safe("connect", err, ad...)
	}
	defer c.Close()
	if port != "465" {
		if ok, _ := c.Extension("STARTTLS"); !ok {
			return errors.New("mail: сервер не поддерживает STARTTLS")
		}
		if err := c.StartTLS(tc); err != nil {
			return safe("starttls", err, ad...)
		}
	}
	if s.User != "" {
		if err := c.Auth(smtp.PlainAuth("", s.User, s.Password, host)); err != nil {
			return errors.New("mail: SMTP: ошибка авторизации")
		}
	}
	if err := c.Mail(fa.Address); err != nil {
		return safe("mail", err, ad...)
	}
	if err := c.Rcpt(m.To); err != nil {
		return safe("rcpt", err, ad...)
	}
	w, err := c.Data()
	if err != nil {
		return safe("data", err, ad...)
	}
	if _, err := w.Write(msg); err != nil {
		return safe("data", err, ad...)
	}
	if err := w.Close(); err != nil {
		return safe("data", err, ad...)
	}
	return safe("quit", c.Quit(), ad...)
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
		return safe("outbox", err)
	}
	r := make([]byte, 4)
	_, _ = rand.Read(r)
	name := filepath.Join(o.Dir, time.Now().UTC().Format("20060102T150405.000000000")+"-"+hex.EncodeToString(r)+".eml")
	if err := os.WriteFile(name, msg, 0o600); err != nil {
		return safe("outbox", err)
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
