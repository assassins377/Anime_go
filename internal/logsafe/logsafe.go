// Package logsafe — журнал процесса без адресов email (L3 O2, ADR 0028). Обработчик slog заменяет
// всё, похожее на адрес, в сообщении и во всех значениях (строки, ошибки, Stringer, прочее после
// форматирования) на «[email]». Это последняя линия: места, где адрес известен, не пишут его сами.
package logsafe

import (
	"fmt"
	"io"
	"log/slog"
	"os"
	"regexp"
)

// Redacted — замена адреса в журнале.
const Redacted = "[email]"

// emailRe — «что-то@домен.зона», включая не-ASCII; заодно скрывает user@host в строках подключения.
var emailRe = regexp.MustCompile(`[^\s<>()\[\]{}"'` + "`" + `,;:=@/\\]+@[^\s<>()\[\]{}"'` + "`" + `,;:=@/\\]+\.[^\s<>()\[\]{}"'` + "`" + `,;:=@/\\]+`)

// Scrub — строка без адресов email.
func Scrub(s string) string {
	return emailRe.ReplaceAllString(s, Redacted)
}

func scrubValue(v slog.Value) slog.Value {
	switch v.Kind() {
	case slog.KindString:
		return slog.StringValue(Scrub(v.String()))
	case slog.KindAny:
		switch x := v.Any().(type) {
		case nil:
			return v
		case error:
			return slog.StringValue(Scrub(x.Error()))
		case fmt.Stringer:
			return slog.StringValue(Scrub(x.String()))
		default:
			return slog.StringValue(Scrub(fmt.Sprintf("%+v", x)))
		}
	}
	return v
}

// ReplaceAttr — для slog.HandlerOptions: вызывается и для msg, и для каждого значения в группах.
func ReplaceAttr(_ []string, a slog.Attr) slog.Attr {
	a.Value = scrubValue(a.Value)
	return a
}

// New — текстовый журнал с очисткой адресов.
func New(w io.Writer, level slog.Leveler) *slog.Logger {
	return slog.New(slog.NewTextHandler(w, &slog.HandlerOptions{Level: level, ReplaceAttr: ReplaceAttr}))
}

// Install — журнал по умолчанию (slog и пакет log) в stderr с очисткой адресов.
func Install() {
	slog.SetDefault(New(os.Stderr, slog.LevelInfo))
}

// Writer — io.Writer, очищающий адреса в каждой записи (для сторонних журналов, например Echo).
func Writer(w io.Writer) io.Writer { return scrubWriter{w} }

type scrubWriter struct{ w io.Writer }

func (s scrubWriter) Write(p []byte) (int, error) {
	if _, err := io.WriteString(s.w, Scrub(string(p))); err != nil {
		return 0, err
	}
	return len(p), nil
}
