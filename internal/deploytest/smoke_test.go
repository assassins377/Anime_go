// Package deploytest проверяет scripts/smoke.sh (проверку готовности после деплоя) на поддельном сервере.
package deploytest

import (
	"net/http"
	"net/http/httptest"
	"os"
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
	flaky      string // путь, отдающий 500 первые flakyN раз
	flakyN     int32
	flakyCalls atomic.Int32
	emptyCat   bool // пустой каталог: «Ничего не найдено.»; /anime/frieren — 500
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
	if r.URL.Path == "/age" {
		if r.Method == http.MethodGet {
			_, _ = w.Write([]byte(`<form method="post"><input type="hidden" name="_csrf" value="tok"></form>`))
			return
		}
		if err := r.ParseForm(); err != nil || r.FormValue("confirm") != "yes" || r.FormValue("_csrf") != "tok" {
			http.Error(w, "csrf", http.StatusForbidden)
			return
		}
		http.SetCookie(w, &http.Cookie{Name: "age_ok", Value: "v2.1.2.test", Path: "/"})
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	if c, err := r.Cookie("age_ok"); err != nil || !strings.HasPrefix(c.Value, "v2.") {
		http.Redirect(w, r, "/age", http.StatusSeeOther)
		return
	}
	if f.emptyCat && p == "/anime/frieren" {
		http.Error(w, "should be skipped", http.StatusInternalServerError)
		return
	}
	if f.emptyCat && (p == "/catalog" || p == "/search") {
		_, _ = w.Write([]byte("Ничего не найдено."))
		return
	}
	if p == f.flaky && f.flakyCalls.Add(1) <= f.flakyN {
		http.Error(w, "slow", http.StatusBadGateway)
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

func run(t *testing.T, f *fake, timeout string, env ...string) (int, string) {
	t.Helper()
	if _, err := exec.LookPath("curl"); err != nil {
		t.Skip("нет curl")
	}
	srv := httptest.NewServer(f)
	defer srv.Close()
	cmd := exec.Command("bash", "../../scripts/smoke.sh", srv.URL)
	cmd.Env = append(append(cmd.Environ(), "SMOKE_READY_TIMEOUT="+timeout), env...)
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

func TestSmokeSkipTitle(t *testing.T) {
	code, out := run(t, &fake{emptyCat: true}, "5", "SMOKE_SKIP_TITLE=1")
	if code != 0 || !strings.Contains(out, "smoke: OK") || !strings.Contains(out, "пропуск /anime/frieren") {
		t.Fatalf("код %d:\n%s", code, out)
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

func TestSmokeRetries(t *testing.T) {
	code, out := run(t, &fake{flaky: "/catalog", flakyN: 2}, "5", "SMOKE_RETRIES=3")
	if code != 0 || !strings.Contains(out, "повтор /catalog") {
		t.Fatalf("с повторами должно пройти, код %d:\n%s", code, out)
	}
	code, out = run(t, &fake{flaky: "/catalog", flakyN: 2}, "5")
	if code != 2 || !strings.Contains(out, "FAIL /catalog: код 502") {
		t.Fatalf("без повторов должно упасть, код %d:\n%s", code, out)
	}
}

// deploy.sh: установка и откат — в install.sh на сервере, проверка с машины деплоя не фатальна.
func TestDeployScriptSmokeLayout(t *testing.T) {
	read := func(p string) string {
		b, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	s := read("../../deploy/server/deploy.sh")
	i := strings.Index(s, "<<'REMOTE'")
	j := strings.LastIndex(s, "\nREMOTE\n")
	if i < 0 || j < i {
		t.Fatal("нет heredoc REMOTE")
	}
	remote, local := s[i:j], s[j:]
	if !strings.Contains(remote, "deploy/server/install.sh") {
		t.Error("серверная часть должна вызывать install.sh")
	}
	if !strings.Contains(s, "RELEASE") {
		t.Error("в архив должен попадать RELEASE (коммит)")
	}
	inst := read("../../deploy/server/install.sh")
	for _, want := range []string{`bash "$SMOKE" "$LOCAL_URL"`, `bash "$SMOKE" "$PUBLIC_URL"`, "ОТКАТ", "MANIFEST", "daemon-reload", "validate", "up -d --wait db"} {
		if !strings.Contains(inst, want) {
			t.Errorf("в install.sh нет %q", want)
		}
	}
	if strings.Contains(inst, "down -v") || strings.Contains(inst, "compose down") {
		t.Error("install.sh не должен останавливать/удалять БД")
	}
	if !strings.Contains(local, "ПРЕДУПРЕЖДЕНИЕ") || !strings.Contains(local, "STRICT_REMOTE_SMOKE") || !strings.Contains(local, "SMOKE_RETRIES=") {
		t.Error("локальная проверка должна быть предупреждением с повторами и STRICT_REMOTE_SMOKE")
	}
}

// TestDeployShipsLibAgeConfirm — smoke.sh и restore-test.sh подключают helper;
// без него install.sh падает на «No such file or directory».
func TestDeployShipsLibAgeConfirm(t *testing.T) {
	b, err := os.ReadFile("../../deploy/server/deploy.sh")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), "scripts/lib-age-confirm.sh") {
		t.Fatal("deploy.sh не копирует scripts/lib-age-confirm.sh в релиз")
	}
}

// Caddy не раздаёт файлы напрямую: постеры и всё прочее — через приложение и ageGate (ADR 0001).
func TestCaddyfileNoDirectFileServing(t *testing.T) {
	b, err := os.ReadFile("../../deploy/server/Caddyfile")
	if err != nil {
		t.Fatal(err)
	}
	for i, line := range strings.Split(string(b), "\n") {
		f := strings.Fields(line)
		if len(f) == 0 || strings.HasPrefix(f[0], "#") {
			continue
		}
		switch f[0] {
		case "file_server", "root", "handle_path", "try_files":
			t.Errorf("строка %d: %q — раздача мимо приложения", i+1, strings.TrimSpace(line))
		}
		if strings.Contains(line, "/media") {
			t.Errorf("строка %d: отдельный маршрут /media в Caddy", i+1)
		}
	}
	if !strings.Contains(string(b), "reverse_proxy 127.0.0.1:8081") {
		t.Error("нет reverse_proxy на приложение")
	}
	if !strings.Contains(string(b), "{$SITE_DOMAIN}") {
		t.Error("домен Caddy должен задаваться {$SITE_DOMAIN}, а не именем хоста в репозитории")
	}
	if strings.Contains(string(b), "hentaiplus.com.ru") {
		t.Error("в Caddyfile не должно быть отфильтрованного домена")
	}
}
