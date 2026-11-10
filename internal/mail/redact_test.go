package mail

import (
	"bufio"
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http/httptest"
	"strings"
	"testing"

	"goanime/internal/logsafe"
)

// smtpServer — STARTTLS-сервер, отвечающий на этап stage ответом reply (с адресом получателя).
func smtpServer(t *testing.T, stage, reply string) (addr string, roots *tls.Config) {
	t.Helper()
	hs := httptest.NewUnstartedServer(nil)
	hs.StartTLS()
	t.Cleanup(hs.Close)
	cert := hs.TLS.Certificates[0]
	pool := x509.NewCertPool()
	pool.AddCert(hs.Certificate())
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	go func() {
		c, err := l.Accept()
		if err != nil {
			return
		}
		defer c.Close()
		var conn net.Conn = c
		r := bufio.NewReader(conn)
		w := func(s string) { _, _ = conn.Write([]byte(s)) }
		w("220 test ESMTP\r\n")
		for {
			line, err := r.ReadString('\n')
			if err != nil {
				return
			}
			cmd := strings.ToUpper(strings.Fields(line + " x")[0])
			switch {
			case strings.EqualFold(stage, cmd) || (stage == "RCPT" && strings.HasPrefix(cmd, "RCPT")):
				w(reply + "\r\n")
				if stage != "RCPT" {
					return
				}
			case cmd == "EHLO":
				w("250-test\r\n250-STARTTLS\r\n250 AUTH PLAIN\r\n")
			case cmd == "STARTTLS":
				w("220 go\r\n")
				tc := tls.Server(conn, &tls.Config{Certificates: []tls.Certificate{cert}})
				if tc.Handshake() != nil {
					return
				}
				conn, r = tc, bufio.NewReader(tc)
				w = func(s string) { _, _ = conn.Write([]byte(s)) }
			case cmd == "QUIT":
				w("221 bye\r\n")
				return
			default:
				w("250 ok\r\n")
			}
		}
	}()
	return l.Addr().String(), &tls.Config{RootCAs: pool}
}

// TestSMTPErrorHasNoAddress — L3 O2: ответ сервера с адресом получателя (и отправителя) не попадает
// ни в текст ошибки, ни в журнал, ни через %+v; код ответа и этап остаются для диагностики.
func TestSMTPErrorHasNoAddress(t *testing.T) {
	const to = "Victim.Name+tag@example.com"
	for _, tc := range []struct{ stage, reply string }{
		{"RCPT", "550 5.1.1 <" + to + ">: Recipient address rejected: User unknown"},
		{"RCPT", "550 5.1.1 " + strings.ToLower(to) + " unknown (from noreply@hentaiplus.example)"},
		{"MAIL", "553 5.7.1 <noreply@hentaiplus.example>: Sender rejected for " + to},
		{"DATA", "554 5.7.1 rejected: spam to " + to},
	} {
		addr, tcfg := smtpServer(t, tc.stage, tc.reply)
		err := SMTP{Addr: addr, From: "Hentaiplus <noreply@hentaiplus.example>", TLS: tcfg}.Send(context.Background(), Message{To: to, Subject: "s", Text: "t"})
		var se *SendError
		if !errors.As(err, &se) || se.Code == 0 || se.Code != atoi(tc.reply[:3]) {
			t.Fatalf("%s: %T %v", tc.stage, err, err)
		}
		var b bytes.Buffer
		logsafe.New(&b, slog.LevelInfo).Error("viewer mail", "err", err)
		for _, s := range []string{err.Error(), fmt.Sprintf("%+v %#v", err, err), b.String()} {
			if strings.Contains(strings.ToLower(s), "victim") || strings.Contains(s, "noreply@") {
				t.Fatalf("%s: адрес в ошибке: %s", tc.stage, s)
			}
		}
		if !strings.Contains(err.Error(), logsafe.Redacted) {
			t.Fatalf("%s: %s", tc.stage, err)
		}
	}
}

func atoi(s string) (n int) {
	for _, c := range s {
		n = n*10 + int(c-'0')
	}
	return n
}
