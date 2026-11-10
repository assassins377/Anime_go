package deploytest

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// TestCaddyLogRedactsLinkTokens — ADR 0025: одноразовые токены из ссылок писем (?t=) не попадают в журнал Caddy.
// Имена параметров берутся из кода, формирующего ссылки, чтобы новый параметр не прошёл незамеченным.
// Проверено вручную с Caddy 2.6.4: uri в журнале — "/account/invite?t=REDACTED&x=1".
func TestCaddyLogRedactsLinkTokens(t *testing.T) {
	b, err := os.ReadFile("../../deploy/server/Caddyfile")
	if err != nil {
		t.Fatal(err)
	}
	cf := string(b)
	i := strings.Index(cf, "\tlog {")
	if i < 0 {
		t.Fatal("нет блока log")
	}
	logBlock := cf[i:]
	for _, want := range []string{"format filter {", "wrap json", "request>uri query {"} {
		if !strings.Contains(logBlock, want) {
			t.Fatalf("в журнале Caddy нет %q", want)
		}
	}
	files, _ := filepath.Glob("../../internal/viewer/*.go")
	re := regexp.MustCompile(`"\?([a-z_]+)="`)
	params := map[string]bool{}
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		src, _ := os.ReadFile(f)
		for _, m := range re.FindAllStringSubmatch(string(src), -1) {
			params[m[1]] = true
		}
	}
	if !params["t"] {
		t.Fatal("не нашли параметр токена в internal/viewer — тест устарел")
	}
	for p := range params {
		if !regexp.MustCompile(`(?m)^\s*(replace|delete|hash) ` + p + `\b`).MatchString(logBlock) {
			t.Errorf("параметр ?%s= не маскируется в журнале Caddy", p)
		}
	}
}
