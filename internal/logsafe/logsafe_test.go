package logsafe

import (
	"bytes"
	"errors"
	"fmt"
	"log"
	"log/slog"
	"strings"
	"testing"
)

type str struct{}

func (str) String() string { return "stringer bob@example.org" }

func TestScrub(t *testing.T) {
	for in, want := range map[string]string{
		"550 5.1.1 <a.b+c@example.com>: Recipient rejected": "550 5.1.1 <[email]>: Recipient rejected",
		"to=Иван@почта.рф ok":                               "to=[email] ok",
		"postgres://goanime@127.0.0.1:5433/x":               "postgres://[email]:5433/x",
		"ip=192.0.2.1 code=@home":                           "ip=192.0.2.1 code=@home",
	} {
		if got := Scrub(in); got != want {
			t.Errorf("%q → %q, ждали %q", in, got, want)
		}
	}
}

// TestLoggerNoAddress — адрес не попадает в журнал ни через сообщение, ни через строку, ошибку
// (в том числе обёрнутую), Stringer, группу, структуру, ни через пакет log после Install.
func TestLoggerNoAddress(t *testing.T) {
	var b bytes.Buffer
	l := New(&b, slog.LevelDebug)
	inner := errors.New("RCPT TO: 550 <victim@example.com> no such user")
	l.Error("письмо для victim@example.com", "err", fmt.Errorf("mail: %w", inner), "to", "victim@example.com",
		"s", str{}, slog.Group("g", "email", "victim@example.com"), "m", map[string]string{"e": "victim@example.com"})
	l.With("who", "victim@example.com").WithGroup("x").Info("ok", "e", "victim@example.com")
	out := b.String()
	if strings.Contains(out, "@example") || strings.Count(out, Redacted) < 7 {
		t.Fatalf("адрес в журнале:\n%s", out)
	}
	old := slog.Default()
	defer slog.SetDefault(old)
	b.Reset()
	slog.SetDefault(New(&b, slog.LevelInfo))
	log.Printf("http: error for victim@example.com")
	if strings.Contains(b.String(), "victim@") || !strings.Contains(b.String(), Redacted) {
		t.Fatalf("пакет log: %s", b.String())
	}
}

func TestWriter(t *testing.T) {
	var b bytes.Buffer
	w := Writer(&b)
	if n, err := w.Write([]byte("err a@example.com\n")); err != nil || n != 18 || b.String() != "err [email]\n" {
		t.Fatalf("%d %v %q", n, err, b.String())
	}
}
