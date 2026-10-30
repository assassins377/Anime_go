// Package deploytest проверяет scripts/smoke.sh (проверку готовности после деплоя) на поддельном сервере.
package deploytest

import (
	"net/http"
	"net/http/httptest"
	"os/exec"
	"strings"
	"sync/atomic"
	"testing"
)

type fake struct {
	readyAfter int32 // /readyz отдаёт 503 первые N раз
	readyCalls atomic.Int32
	break_     string // путь, который сломан (500)
	noMarker   string // путь без маркера
}

func (f *fake) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	p := r.URL.Path
	if p == "/readyz" {
		if f.readyCalls.Add(1) <= f.readyAfter {
			http.Error(w, "db unavailable", http.StatusServiceUnavailable)
			return
		}
		_, _ = w.Write([]byte("ok"))
		return
	}
	if c, err := r.Cookie("age_ok"); err != nil || c.Value != "v1" {
		http.Redirect(w, r, "/age", http.StatusSeeOther)
		return
	}
	if p == f.break_ {
		http.Error(w, "boom", http.StatusInternalServerError)
		return
	}
	body := map[string]string{
		"/":               `<title>Главная — Hentaiplus</title><link href="/static/app.css?v=abc" rel="stylesheet">`,
		"/catalog":        `Найдено: 30`,
		"/search":         `Найдено: 3`,
		"/anime/frieren":  `<h1>Фрирен</h1>`,
		"/help":           `<h1>Помощь</h1>`,
		"/static/app.css": `body{}`,
	}[p]
	if body == "" {
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte("Страница не найдена"))
		return
	}
	if p == f.noMarker {
		body = "пусто"
	}
	_, _ = w.Write([]byte(body))
}

func run(t *testing.T, f *fake, timeout string) (int, string) {
	t.Helper()
	if _, err := exec.LookPath("curl"); err != nil {
		t.Skip("нет curl")
	}
	srv := httptest.NewServer(f)
	defer srv.Close()
	cmd := exec.Command("bash", "../../scripts/smoke.sh", srv.URL)
	cmd.Env = append(cmd.Environ(), "SMOKE_READY_TIMEOUT="+timeout)
	out, _ := cmd.CombinedOutput()
	return cmd.ProcessState.ExitCode(), string(out)
}

func TestSmokeOK(t *testing.T) {
	f := &fake{readyAfter: 2} // готовность не сразу — скрипт ждёт
	code, out := run(t, f, "10")
	if code != 0 || !strings.Contains(out, "smoke: OK") || f.readyCalls.Load() < 3 {
		t.Fatalf("код %d, вызовов readyz %d:\n%s", code, f.readyCalls.Load(), out)
	}
}

func TestSmokeReadyTimeout(t *testing.T) {
	code, out := run(t, &fake{readyAfter: 1 << 30}, "2")
	if code != 1 || !strings.Contains(out, "FAIL /readyz = 503") {
		t.Fatalf("код %d:\n%s", code, out)
	}
}

func TestSmokeNoServer(t *testing.T) {
	cmd := exec.Command("bash", "../../scripts/smoke.sh", "http://127.0.0.1:1")
	cmd.Env = append(cmd.Environ(), "SMOKE_READY_TIMEOUT=1")
	out, _ := cmd.CombinedOutput()
	if cmd.ProcessState.ExitCode() != 1 || !strings.Contains(string(out), "FAIL /readyz = 000") {
		t.Fatalf("%d:\n%s", cmd.ProcessState.ExitCode(), out)
	}
}

func TestSmokePageFailures(t *testing.T) {
	for name, f := range map[string]*fake{
		"500 на каталоге":     {break_: "/catalog"},
		"нет маркера на help": {noMarker: "/help"},
		"нет CSS":             {break_: "/static/app.css"},
	} {
		code, out := run(t, f, "5")
		if code != 2 || !strings.Contains(out, "smoke: FAIL") {
			t.Errorf("%s: код %d:\n%s", name, code, out)
		}
	}
}
