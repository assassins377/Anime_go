package deploytest

import (
	"os"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"goanime/internal/poster"
)

// posterRe — шаблон маршрута загрузки постера; тот же, что posterUploadPath в internal/server/admin_stage4.go.
const posterRe = `^/admin/anime/[0-9]+/poster$`

// caddySize разбирает размер Caddy (go-humanize: MB = 10^6, MiB = 2^20).
func caddySize(t *testing.T, s string) int64 {
	t.Helper()
	units := []struct {
		suf string
		mul int64
	}{{"KiB", 1 << 10}, {"MiB", 1 << 20}, {"KB", 1000}, {"MB", 1000 * 1000}}
	for _, u := range units {
		if n, ok := strings.CutSuffix(s, u.suf); ok {
			v, err := strconv.ParseInt(n, 10, 64)
			if err != nil {
				t.Fatalf("размер %q: %v", s, err)
			}
			return v * u.mul
		}
	}
	t.Fatalf("размер %q: неизвестная единица", s)
	return 0
}

// Лимит тела в Caddy (ADR 0008): постер — не меньше предела приложения, остальное — 1 МБ.
// Матчеры взаимоисключающие: два request_body на одном запросе дали бы меньший из лимитов.
func TestCaddyfileRequestBodyLimits(t *testing.T) {
	src, err := os.ReadFile("../../internal/server/admin_stage4.go")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(src), "regexp.MustCompile(`"+posterRe+"`)") {
		t.Fatalf("шаблон маршрута постера в приложении не совпадает с %s", posterRe)
	}
	re := regexp.MustCompile(posterRe) // Caddy использует тот же пакет regexp
	for path, want := range map[string]bool{
		"/admin/anime/12/poster": true, "/admin/anime/12": false, "/admin/anime/12/poster/x": false,
		"/admin/anime/x/poster": false, "/x/admin/anime/1/poster": false, "/login": false,
	} {
		if re.MatchString(path) != want {
			t.Errorf("%s: совпадение с шаблоном постера = %v, ожидалось %v", path, !want, want)
		}
	}
	posterMax := int64(poster.MaxBytes + 64<<10) // posterBodyMax в internal/server

	for _, f := range []string{"../../deploy/server/Caddyfile", "../../deploy/Caddyfile"} {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		matchers := map[string]string{}
		limits := map[string]int64{}
		var cur string
		for _, line := range strings.Split(string(b), "\n") {
			fl := strings.Fields(line)
			if len(fl) == 0 || strings.HasPrefix(fl[0], "#") {
				continue
			}
			switch {
			case strings.HasPrefix(fl[0], "@"):
				matchers[fl[0]] = strings.Join(fl[1:], " ")
			case fl[0] == "request_body":
				if len(fl) != 3 || !strings.HasPrefix(fl[1], "@") || fl[2] != "{" {
					t.Errorf("%s: request_body без именованного матчера: %q", f, strings.TrimSpace(line))
					continue
				}
				cur = fl[1]
			case fl[0] == "max_size" && cur != "":
				limits[cur] = caddySize(t, fl[1])
				cur = ""
			}
		}
		if len(limits) != 2 {
			t.Fatalf("%s: ожидалось два request_body (@poster, @other), есть %v", f, limits)
		}
		if got := matchers["@poster"]; got != "path_regexp "+posterRe {
			t.Errorf("%s: @poster = %q", f, got)
		}
		if got := matchers["@other"]; got != "not path_regexp "+posterRe {
			t.Errorf("%s: @other = %q, нужно отрицание того же шаблона", f, got)
		}
		if l := limits["@poster"]; l < posterMax {
			t.Errorf("%s: лимит постера %d < предела приложения %d", f, l, posterMax)
		}
		if l := limits["@poster"]; l > 8<<20 {
			t.Errorf("%s: лимит постера %d слишком велик (read_body 10s)", f, l)
		}
		if l := limits["@other"]; l != 1000*1000 {
			t.Errorf("%s: общий лимит %d, ожидался 1MB", f, l)
		}
	}
}
