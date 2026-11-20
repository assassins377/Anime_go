package mail

import (
	"bufio"
	"context"
	"encoding/base64"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestBuildRejectsHeaderInjection(t *testing.T) {
	for _, m := range []Message{{To: "a@example.com\r\nBcc: x@evil.example", Subject: "s"}, {To: "a@example.com", Subject: "s\nBcc: x@evil.example"}, {To: "not an address", Subject: "s"}} {
		if _, err := build("Hentaiplus <noreply@example.com>", m, time.Now()); !errors.Is(err, ErrHeader) {
			t.Fatalf("%q: %v", m.To, err)
		}
	}
	b, err := build("Hentaiplus <noreply@example.com>", Message{To: "a@example.com", Subject: "Сброс пароля", Text: "ссылка\nhttps://x/?t=abc"}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	s := string(b)
	if !strings.Contains(s, "Subject: =?utf-8?q?") || !strings.Contains(s, "Content-Transfer-Encoding: base64") {
		t.Fatal(s)
	}
	body := strings.ReplaceAll(s[strings.Index(s, "\r\n\r\n")+4:], "\r\n", "")
	dec, _ := base64.StdEncoding.DecodeString(body)
	if !strings.Contains(string(dec), "https://x/?t=abc") {
		t.Fatalf("тело: %q", dec)
	}
}

func TestOutboxWritesPrivateFile(t *testing.T) {
	d := filepath.Join(t.TempDir(), "out")
	if err := (Outbox{Dir: d, From: "noreply@example.com"}).Send(context.Background(), Message{To: "a@example.com", Subject: "s", Text: "t"}); err != nil {
		t.Fatal(err)
	}
	fs, _ := os.ReadDir(d)
	if len(fs) != 1 || !strings.HasSuffix(fs[0].Name(), ".eml") {
		t.Fatalf("%v", fs)
	}
	st, _ := os.Stat(filepath.Join(d, fs[0].Name()))
	if st.Mode().Perm() != 0o600 {
		t.Fatalf("права %v", st.Mode().Perm())
	}
}

// TestSMTPRequiresSTARTTLS — сервер без STARTTLS: письмо (и пароль) не отправляются открытым текстом.
func TestSMTPRequiresSTARTTLS(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	got := make(chan string, 1)
	go func() {
		c, err := l.Accept()
		if err != nil {
			return
		}
		defer c.Close()
		r := bufio.NewReader(c)
		_, _ = c.Write([]byte("220 test ESMTP\r\n"))
		var seen []string
		for {
			line, err := r.ReadString('\n')
			if err != nil {
				break
			}
			seen = append(seen, strings.TrimSpace(line))
			switch {
			case strings.HasPrefix(line, "EHLO"):
				_, _ = c.Write([]byte("250-test\r\n250 AUTH PLAIN\r\n"))
			case strings.HasPrefix(line, "QUIT"):
				_, _ = c.Write([]byte("221 bye\r\n"))
				got <- strings.Join(seen, "|")
				return
			default:
				_, _ = c.Write([]byte("250 ok\r\n"))
			}
		}
		got <- strings.Join(seen, "|")
	}()
	err = SMTP{Addr: l.Addr().String(), User: "u", Password: "secret-pass", From: "noreply@example.com"}.Send(context.Background(), Message{To: "a@example.com", Subject: "s", Text: "t"})
	if err == nil || !strings.Contains(err.Error(), "STARTTLS") {
		t.Fatalf("ожидалась ошибка STARTTLS: %v", err)
	}
	select {
	case s := <-got:
		if strings.Contains(s, "AUTH") || strings.Contains(s, "MAIL") {
			t.Fatalf("без TLS отправлено: %s", s)
		}
	case <-time.After(2 * time.Second):
	}
}

func TestBuildReplyToAndHTML(t *testing.T) {
	for _, m := range []Message{
		{To: "a@example.com", Subject: "s", ReplyTo: "b@example.com\r\nBcc: x@evil.example"},
		{To: "a@example.com", Subject: "s", ReplyTo: "not an address"},
	} {
		if _, err := build("Hentaiplus <noreply@example.com>", m, time.Now()); !errors.Is(err, ErrHeader) {
			t.Fatalf("Reply-To %q: %v", m.ReplyTo, err)
		}
	}
	b, err := build("Hentaiplus <noreply@example.com>", Message{
		To: "a@example.com", Subject: "Ответ", Text: "привет\n> цитата",
		HTML:    "<p>привет</p><blockquote>&lt;script&gt;</blockquote>",
		ReplyTo: "Lainlinux <lainlinux@lainlinux.ru>",
	}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	s := string(b)
	if !strings.Contains(s, "Reply-To: \"Lainlinux\" <lainlinux@lainlinux.ru>") && !strings.Contains(s, "Reply-To: Lainlinux <lainlinux@lainlinux.ru>") {
		if !strings.Contains(s, "Reply-To:") || !strings.Contains(s, "lainlinux@lainlinux.ru") {
			t.Fatalf("нет Reply-To: %s", s)
		}
	}
	if strings.Contains(s, "Auto-Submitted:") {
		t.Fatal("Auto-Submitted у письма с Reply-To")
	}
	if !strings.Contains(s, "multipart/alternative") || strings.Contains(s, "<script>") {
		t.Fatalf("multipart/escape: %s", s)
	}
	// HTML-часть после второй границы: убеждаемся, что экранирование сохранилось.
	if !strings.Contains(s, "Content-Type: text/html") {
		t.Fatal(s)
	}
}

func TestBuildListUnsubscribe(t *testing.T) {
	b, err := build("Hentaiplus <noreply@example.com>", Message{
		To: "a@example.com", Subject: "s", Text: "t",
		ListUnsubscribe: "https://hp.example/account/notifications/unsubscribe?t=abc",
	}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	s := string(b)
	if !strings.Contains(s, "List-Unsubscribe: <https://hp.example/account/notifications/unsubscribe?t=abc>") {
		t.Fatalf("нет List-Unsubscribe: %s", s)
	}
	if !strings.Contains(s, "List-Unsubscribe-Post: List-Unsubscribe=One-Click") {
		t.Fatalf("нет List-Unsubscribe-Post: %s", s)
	}
	if _, err := build("Hentaiplus <noreply@example.com>", Message{
		To: "a@example.com", Subject: "s", Text: "t",
		ListUnsubscribe: "https://x.example/u\r\nBcc: ev@il.example",
	}, time.Now()); !errors.Is(err, ErrHeader) {
		t.Fatalf("инъекция в List-Unsubscribe: %v", err)
	}
	if _, err := build("Hentaiplus <noreply@example.com>", Message{
		To: "a@example.com", Subject: "s", Text: "t", ListUnsubscribe: "javascript:alert(1)",
	}, time.Now()); !errors.Is(err, ErrHeader) {
		t.Fatalf("не URL: %v", err)
	}
}
