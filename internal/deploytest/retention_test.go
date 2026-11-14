package deploytest

import (
	"os"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// retentionDays — срок хранения технических журналов, обещанный на /privacy (ADR 0009).
const retentionDays = 15

func read(t *testing.T, p string) string {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func intAfter(t *testing.T, s, re string) int {
	t.Helper()
	m := regexp.MustCompile(re).FindStringSubmatch(s)
	if m == nil {
		t.Fatalf("не найдено %q", re)
	}
	n, err := strconv.Atoi(m[1])
	if err != nil {
		t.Fatal(err)
	}
	return n
}

// Конфиги журналов и текст /privacy обещают одно и то же: записи не старше retentionDays дней.
func TestLogRetentionConsistent(t *testing.T) {
	caddy := read(t, "../../deploy/server/Caddyfile")
	lr := read(t, "../../deploy/server/logrotate-goanime")
	jd := read(t, "../../deploy/server/journald-goanime.conf")

	// Caddy: каждый файловый журнал без собственной ротации и под logrotate.
	files := regexp.MustCompile(`(?m)^\s*output file (\S+)\s*\{([^}]*)\}`).FindAllStringSubmatch(caddy, -1)
	if len(files) == 0 {
		t.Fatal("в Caddyfile нет журнала доступа в файл")
	}
	for _, f := range files {
		if !strings.Contains(f[2], "roll_disabled") || strings.Contains(f[2], "roll_size") || strings.Contains(f[2], "roll_keep") {
			t.Errorf("%s: ротация Caddy должна быть выключена (roll_disabled), срок задаёт logrotate", f[1])
		}
		if !strings.Contains(lr, f[1]+" {") {
			t.Errorf("%s не описан в logrotate-goanime", f[1])
		}
	}

	// logrotate: раз в сутки, архивов + текущий файл ≤ срока.
	for _, w := range []string{"daily", "copytruncate", "missingok"} {
		if !regexp.MustCompile(`(?m)^\s*` + w + `\s*$`).MatchString(lr) {
			t.Errorf("logrotate: нет %s", w)
		}
	}
	if n := intAfter(t, lr, `(?m)^\s*rotate (\d+)\s*$`); n+1 > retentionDays {
		t.Errorf("logrotate: rotate %d + текущий файл > %d дней", n, retentionDays)
	}
	if n := intAfter(t, lr, `(?m)^\s*maxage (\d+)\s*$`); n > retentionDays {
		t.Errorf("logrotate: maxage %d > %d", n, retentionDays)
	}
	if n := intAfter(t, lr, `-mtime \+(\d+)`); n+1 > retentionDays {
		t.Errorf("logrotate: старые архивы Caddy живут %d+1 дней > %d", n, retentionDays)
	}

	// journald: файл закрывается раз в сутки, удаляется, когда все записи старше срока − 1 сутки.
	if !regexp.MustCompile(`(?m)^MaxFileSec=1day$`).MatchString(jd) {
		t.Error("journald: нужен MaxFileSec=1day")
	}
	if n := intAfter(t, jd, `(?m)^MaxRetentionSec=(\d+)day$`); n+1 > retentionDays {
		t.Errorf("journald: MaxRetentionSec=%dday + сутки файла > %d дней", n, retentionDays)
	}

	// Сообщения приложения и Caddy не уходят в syslog с недельной ротацией.
	if !strings.Contains(read(t, "../../deploy/server/goanime.service"), "SyslogIdentifier=goanime\n") {
		t.Error("goanime.service: нет SyslogIdentifier=goanime")
	}
	rs := read(t, "../../deploy/server/rsyslog-goanime.conf")
	if !strings.Contains(rs, `$programname == "goanime"`) || !strings.Contains(rs, `$programname == "caddy"`) || !strings.Contains(rs, "then stop") {
		t.Error("rsyslog-goanime.conf: goanime и caddy должны останавливаться до записи в syslog")
	}

	// Обещание на /privacy совпадает со сроком.
	phrase := "не дольше " + strconv.Itoa(retentionDays) + " дней"
	if !strings.Contains(read(t, "../../web/templates/pages.templ"), phrase) &&
		!strings.Contains(read(t, "../../internal/i18n/catalog.go"), phrase) {
		t.Errorf("/privacy: нет срока «%s»", phrase)
	}
}
