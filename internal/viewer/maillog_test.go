package viewer

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"goanime/internal/logsafe"
	"goanime/internal/mail"
)

type lockedBuf struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *lockedBuf) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}
func (l *lockedBuf) String() string { l.mu.Lock(); defer l.mu.Unlock(); return l.b.String() }

// leakySender — отправитель, чья ошибка содержит адрес (как ответ SMTP «550 <адрес>»).
type leakySender struct{}

func (leakySender) Send(_ context.Context, m mail.Message) error {
	return fmt.Errorf("relay: %w", errors.New("550 5.1.1 <"+m.To+">: user unknown"))
}

// TestSendLogsNoAddress — L3 O2: ни синхронная, ни фоновая отправка не пишет адрес в журнал,
// даже если отправитель (не наш SMTP) вернул его в ошибке и даже с обычным обработчиком slog.
func TestSendLogsNoAddress(t *testing.T) {
	old := slog.Default()
	t.Cleanup(func() { slog.SetDefault(old) })
	for _, h := range []string{"text", "logsafe"} {
		var b lockedBuf
		if h == "text" {
			slog.SetDefault(slog.New(slog.NewTextHandler(&b, nil)))
		} else {
			slog.SetDefault(logsafe.New(&b, slog.LevelInfo))
		}
		const to = "secret.viewer@example.com"
		if (Service{Mail: leakySender{}, SyncMail: true}).send(mail.Message{To: to, Subject: "s"}, "invite") {
			t.Fatal("ошибка не замечена")
		}
		(Service{Mail: leakySender{}}).send(mail.Message{To: to, Subject: "s"}, "reset")
		for i := 0; i < 200 && strings.Count(b.String(), "viewer mail") < 2; i++ {
			time.Sleep(5 * time.Millisecond)
		}
		out := b.String()
		if strings.Count(out, "viewer mail") != 2 || strings.Contains(out, "secret.viewer") || !strings.Contains(out, "550 5.1.1") {
			t.Fatalf("%s: %s", h, out)
		}
	}
}
