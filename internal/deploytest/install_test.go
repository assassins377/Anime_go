package deploytest

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// env — песочница для deploy/server/install.sh: APP_DIR, unit, Caddyfile и поддельные systemctl/docker/caddy/smoke.
type env struct {
	root, app, unit, caddy, log string
}

func write(t *testing.T, p, s string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(s), 0o755); err != nil {
		t.Fatal(err)
	}
}

func sum(t *testing.T, p string) string {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}

// release пишет комплект релиза ver в каталог dir. web == "broken" — smoke проваливается.
func release(t *testing.T, dir, ver, web string) {
	write(t, filepath.Join(dir, "bin/web"), web)
	write(t, filepath.Join(dir, "bin/migrate"), "#!/bin/sh\nexit 0\n")
	write(t, filepath.Join(dir, "web/static/app.css"), "body{} /* "+ver+" */")
	write(t, filepath.Join(dir, "config/x.yaml"), "v: "+ver)
	write(t, filepath.Join(dir, "scripts/smoke.sh"), "#!/bin/sh\n")
	write(t, filepath.Join(dir, "docker-compose.yml"), "services: {} # "+ver+"\n")
	write(t, filepath.Join(dir, "deploy/server/goanime.service"), "[Service]\nExecStart=/opt/anime_go/bin/web # "+ver+"\n")
	write(t, filepath.Join(dir, "deploy/server/goanime-maintenance.service"), "[Service]\nType=oneshot\n")
	write(t, filepath.Join(dir, "deploy/server/goanime-maintenance.timer"), "[Timer]\nOnCalendar=daily\n")
	write(t, filepath.Join(dir, "deploy/server/maintenance.sh"), "#!/bin/sh\n")
	write(t, filepath.Join(dir, "deploy/server/Caddyfile"), "# "+ver+"\nexample.com\n")
	write(t, filepath.Join(dir, "RELEASE"), ver)
}

func newEnv(t *testing.T) *env {
	if _, err := exec.LookPath("sha256sum"); err != nil {
		t.Skip("нет sha256sum")
	}
	r := t.TempDir()
	e := &env{root: r, app: filepath.Join(r, "app"), unit: filepath.Join(r, "etc/goanime.service"),
		caddy: filepath.Join(r, "etc/Caddyfile"), log: filepath.Join(r, "calls.log")}
	fake := "#!/bin/sh\necho \"$(basename $0) $*\" >> " + e.log + "\n"
	write(t, filepath.Join(r, "fake/systemctl"), fake)
	write(t, filepath.Join(r, "fake/compose"), fake)
	write(t, filepath.Join(r, "fake/caddy"), fake)
	// smoke: провал, если установлен «сломанный» bin/web.
	write(t, filepath.Join(r, "fake/smoke"), fake+"grep -q broken "+e.app+"/bin/web && exit 1\nexit 0\n")
	release(t, e.app, "v1", "good")
	write(t, filepath.Join(e.app, ".env"), "A=1\n")
	write(t, filepath.Join(e.app, ".env.migrate"), "M=1\n")
	write(t, filepath.Join(e.app, "media/p.jpg"), "data")
	// установленная инфраструктура v1
	b, _ := os.ReadFile(filepath.Join(e.app, "deploy/server/goanime.service"))
	write(t, e.unit, string(b))
	b, _ = os.ReadFile(filepath.Join(e.app, "deploy/server/Caddyfile"))
	write(t, e.caddy, string(b))
	return e
}

func (e *env) install(t *testing.T, src string) (int, string) {
	t.Helper()
	cmd := exec.Command("bash", "../../deploy/server/install.sh", src)
	f := filepath.Join(e.root, "fake")
	cmd.Env = append(os.Environ(), "APP_DIR="+e.app, "UNIT="+e.unit, "CADDYFILE="+e.caddy,
		"SYSTEMCTL="+f+"/systemctl", "COMPOSE="+f+"/compose", "CADDY="+f+"/caddy", "SMOKE="+f+"/smoke",
		"MIGRATE=true", "MEDIA_OWNER=", "MAINT_BIN="+filepath.Join(e.root, "lib/maintenance.sh"), "PATH="+os.Getenv("PATH"))
	out, _ := cmd.CombinedOutput()
	return cmd.ProcessState.ExitCode(), string(out)
}

func (e *env) sums(t *testing.T) map[string]string {
	m := map[string]string{"unit": sum(t, e.unit), "caddy": sum(t, e.caddy)}
	for _, p := range []string{"docker-compose.yml", "bin/web", "config/x.yaml", "web/static/app.css", "deploy/server/goanime.service", "RELEASE", ".env", ".env.migrate", "media/p.jpg"} {
		m[p] = sum(t, filepath.Join(e.app, p))
	}
	return m
}

func TestInstallRollbackRestoresWholeRelease(t *testing.T) {
	e := newEnv(t)
	before := e.sums(t)
	src := filepath.Join(e.root, "rel-broken")
	release(t, src, "v2-broken", "broken")
	code, out := e.install(t, src)
	if code == 0 || !strings.Contains(out, "ОТКАТ") || !strings.Contains(out, "совпадают с манифестом") {
		t.Fatalf("код %d:\n%s", code, out)
	}
	after := e.sums(t)
	for k, v := range before {
		if after[k] != v {
			t.Errorf("%s не восстановлен байт в байт", k)
		}
	}
	m, err := os.ReadFile(filepath.Join(e.app, ".prev/MANIFEST"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"release: v1", "app/docker-compose.yml", "infra/goanime.service", "infra/Caddyfile", before["unit"]} {
		if !strings.Contains(string(m), want) {
			t.Errorf("в MANIFEST нет %q:\n%s", want, m)
		}
	}
	calls, _ := os.ReadFile(e.log)
	c := string(calls)
	// при откате: daemon-reload (unit менялся), caddy validate + reload, compose up только db
	if strings.Count(c, "systemctl daemon-reload") < 2 || strings.Count(c, "caddy validate") < 2 || strings.Count(c, "compose up -d --wait db") < 2 {
		t.Errorf("вызовы при откате:\n%s", c)
	}
	if strings.Contains(c, "down") {
		t.Errorf("БД останавливалась:\n%s", c)
	}
}

func TestInstallRollbackSkipsUnchangedInfra(t *testing.T) {
	e := newEnv(t)
	src := filepath.Join(e.root, "rel")
	release(t, src, "v1", "broken") // те же unit/Caddyfile/compose, сломан только бинарник
	code, out := e.install(t, src)
	if code == 0 || !strings.Contains(out, "ОТКАТ") {
		t.Fatalf("код %d:\n%s", code, out)
	}
	for _, s := range []string{"unit изменён", "Caddyfile изменён", "docker-compose.yml изменён"} {
		if strings.Contains(out, s) {
			t.Errorf("лишнее действие при откате: %s\n%s", s, out)
		}
	}
}

func TestInstallOKWritesManifest(t *testing.T) {
	e := newEnv(t)
	src := filepath.Join(e.root, "rel")
	release(t, src, "v2", "good")
	if code, out := e.install(t, src); code != 0 || !strings.Contains(out, "релиз установлен: v2") {
		t.Fatalf("код %d:\n%s", code, out)
	}
	if b, _ := os.ReadFile(e.caddy); !strings.Contains(string(b), "# v2") {
		t.Error("Caddyfile не установлен")
	}
	for _, p := range []string{".prev/MANIFEST", ".current/MANIFEST"} {
		b, err := os.ReadFile(filepath.Join(e.app, p))
		if err != nil || !strings.Contains(string(b), "infra/Caddyfile") {
			t.Errorf("%s: %v\n%s", p, err, b)
		}
	}
	if b, _ := os.ReadFile(filepath.Join(e.app, ".current/MANIFEST")); !strings.Contains(string(b), "release: v2") {
		t.Error(".current/MANIFEST не про v2")
	}
}
