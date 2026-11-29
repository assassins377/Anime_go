package deploytest

import (
	"bytes"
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
	write(t, filepath.Join(dir, "scripts/db/roles.sql"), "SELECT 1;\n")
	write(t, filepath.Join(dir, "bin/media-worker"), "#!/bin/sh\n")
	write(t, filepath.Join(dir, "deploy/server/goanime-media-worker.service"), "[Service]\nExecStart=/opt/anime_go/bin/media-worker\n")
	write(t, filepath.Join(dir, "docker-compose.yml"), "services: {} # "+ver+"\n")
	write(t, filepath.Join(dir, "deploy/server/goanime.service"), "[Service]\nExecStart=/opt/anime_go/bin/web # "+ver+"\n")
	write(t, filepath.Join(dir, "deploy/server/goanime-maintenance.service"), "[Service]\nType=oneshot\n")
	write(t, filepath.Join(dir, "deploy/server/goanime-maintenance.timer"), "[Timer]\nOnCalendar=daily\n")
	write(t, filepath.Join(dir, "deploy/server/goanime-backup.service"), "[Service]\nType=oneshot\n")
	write(t, filepath.Join(dir, "deploy/server/goanime-backup.timer"), "[Timer]\nOnCalendar=daily\n")
	write(t, filepath.Join(dir, "deploy/server/goanime-geoip.service"), "[Service]\nType=oneshot\n")
	write(t, filepath.Join(dir, "deploy/server/goanime-geoip.timer"), "[Timer]\nOnCalendar=monthly\n")
	write(t, filepath.Join(dir, "deploy/server/goanime-restore-test.service"), "[Service]\nType=oneshot\n")
	write(t, filepath.Join(dir, "deploy/server/goanime-restore-test.timer"), "[Timer]\nOnCalendar=weekly\n")
	write(t, filepath.Join(dir, "deploy/server/maintenance.sh"), "#!/bin/sh\n")
	write(t, filepath.Join(dir, "deploy/server/Caddyfile"), "# "+ver+"\nexample.com\n")
	write(t, filepath.Join(dir, "deploy/server/caddy-admin-socket.conf"), "[Service]\nRuntimeDirectory=caddy\n")
	write(t, filepath.Join(dir, "deploy/server/journald-goanime.conf"), "[Journal]\nMaxRetentionSec=14day\n")
	write(t, filepath.Join(dir, "deploy/server/logrotate-goanime"), "/var/log/caddy/goanime.log {\n}\n")
	write(t, filepath.Join(dir, "deploy/server/rsyslog-goanime.conf"), "if ($programname == \"goanime\") then stop\n")
	write(t, filepath.Join(dir, "deploy/monitoring/alerts.yml"), "groups: [] # "+ver+"\n")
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
	write(t, filepath.Join(r, "fake/logrotate"), fake)
	// promtool: провал, если рядом лежит файл-маркер promtool-bad.
	write(t, filepath.Join(r, "fake/promtool"), fake+"test -f "+filepath.Join(r, "promtool-bad")+" && exit 1\nexit 0\n")
	// rsyslogd -N1: провал, если рядом лежит файл-маркер rsyslog-bad.
	write(t, filepath.Join(r, "fake/rsyslogd"), fake+"test -f "+filepath.Join(r, "rsyslog-bad")+" && exit 1\nexit 0\n")
	if err := os.MkdirAll(filepath.Join(r, "etc/rsyslog.d"), 0o755); err != nil {
		t.Fatal(err)
	}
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
		"AGE_ENV_FILE="+filepath.Join(e.root, "root/goanime-age.env"),
		"SYSTEMCTL="+f+"/systemctl", "COMPOSE="+f+"/compose", "CADDY="+f+"/caddy", "SMOKE="+f+"/smoke",
		"MIGRATE=true", "MEDIA_OWNER=", "MEDIA_GROUP=", "WORKER_UNIT="+filepath.Join(e.root, "etc/goanime-media-worker.service"), "MAINT_BIN="+filepath.Join(e.root, "lib/maintenance.sh"), "PATH="+os.Getenv("PATH"),
		"JOURNALD_DROPIN="+filepath.Join(e.root, "etc/journald.conf.d/60-goanime-retention.conf"),
		"CADDY_ADMIN_DROPIN="+filepath.Join(e.root, "etc/caddy.service.d/10-admin-socket.conf"),
		"LOGROTATE_CONF="+filepath.Join(e.root, "etc/logrotate.d/goanime"), "LOGROTATE="+f+"/logrotate",
		"RSYSLOG_DIR="+filepath.Join(e.root, "etc/rsyslog.d"), "RSYSLOGD="+f+"/rsyslogd",
		"CADDY_LOG="+filepath.Join(e.root, "log/caddy/goanime.log"), "STATE_DIR="+filepath.Join(e.root, "state"),
		"PROM_RULES="+filepath.Join(e.root, "etc/prometheus/rules/goanime.yml"), "PROMTOOL="+f+"/promtool")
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

// Срок хранения журналов (ADR 0009): конфиги ставятся, проверяются, службы перезапускаются только при изменении.
func TestInstallLogRetention(t *testing.T) {
	e := newEnv(t)
	src := filepath.Join(e.root, "rel")
	release(t, src, "v2", "good")
	if code, out := e.install(t, src); code != 0 || strings.Contains(out, "предупреждение: срок хранения") {
		t.Fatalf("код %d:\n%s", code, out)
	}
	for _, p := range []string{"etc/journald.conf.d/60-goanime-retention.conf", "etc/logrotate.d/goanime", "etc/rsyslog.d/10-goanime.conf"} {
		if _, err := os.Stat(filepath.Join(e.root, p)); err != nil {
			t.Errorf("не установлен %s", p)
		}
	}
	calls, _ := os.ReadFile(e.log)
	for _, want := range []string{"systemctl restart systemd-journald", "logrotate -d ", "rsyslogd -N1", "systemctl restart rsyslog"} {
		if !strings.Contains(string(calls), want) {
			t.Errorf("нет вызова %q:\n%s", want, calls)
		}
	}
	// Повторная установка с теми же конфигами — без перезапуска journald/rsyslog.
	if err := os.Truncate(e.log, 0); err != nil {
		t.Fatal(err)
	}
	release(t, src, "v3", "good")
	if code, out := e.install(t, src); code != 0 {
		t.Fatalf("код %d:\n%s", code, out)
	}
	calls, _ = os.ReadFile(e.log)
	for _, no := range []string{"systemd-journald", "rsyslog", "logrotate"} {
		if strings.Contains(string(calls), no) {
			t.Errorf("лишний вызов %q при неизменных конфигах:\n%s", no, calls)
		}
	}
}

// rsyslog с ошибкой проверки — свой файл убирается, деплой не падает, есть предупреждение; без rsyslog — файла нет.
func TestInstallLogRetentionRsyslog(t *testing.T) {
	e := newEnv(t)
	write(t, filepath.Join(e.root, "rsyslog-bad"), "")
	src := filepath.Join(e.root, "rel")
	release(t, src, "v2", "good")
	code, out := e.install(t, src)
	if code != 0 || !strings.Contains(out, "убран") || !strings.Contains(out, "предупреждение: срок хранения") {
		t.Fatalf("код %d:\n%s", code, out)
	}
	if _, err := os.Stat(filepath.Join(e.root, "etc/rsyslog.d/10-goanime.conf")); err == nil {
		t.Error("непроверенный конфиг rsyslog оставлен")
	}
	if calls, _ := os.ReadFile(e.log); strings.Contains(string(calls), "restart rsyslog") {
		t.Errorf("rsyslog перезапущен с плохим конфигом:\n%s", calls)
	}

	e2 := newEnv(t)
	if err := os.RemoveAll(filepath.Join(e2.root, "etc/rsyslog.d")); err != nil {
		t.Fatal(err)
	}
	src2 := filepath.Join(e2.root, "rel")
	release(t, src2, "v2", "good")
	if code, out := e2.install(t, src2); code != 0 || strings.Contains(out, "предупреждение: срок хранения") {
		t.Fatalf("без rsyslog: код %d:\n%s", code, out)
	}
}

// media-worker (ADR 0011): роли до миграций, unit ставится; без .env.worker сервис не включается.
func TestInstallMediaWorker(t *testing.T) {
	e := newEnv(t)
	src := filepath.Join(e.root, "rel")
	release(t, src, "v2", "good")
	code, out := e.install(t, src)
	if code != 0 || !strings.Contains(out, "media-worker не включён") {
		t.Fatalf("без .env.worker: %d\n%s", code, out)
	}
	calls, _ := os.ReadFile(e.log)
	if !strings.Contains(string(calls), "compose exec -T db sh -c psql") {
		t.Errorf("roles.sql не применён:\n%s", calls)
	}
	if strings.Contains(string(calls), "goanime-media-worker") {
		t.Errorf("сервис тронут без .env.worker:\n%s", calls)
	}
	if b, err := os.ReadFile(filepath.Join(e.root, "etc/goanime-media-worker.service")); err != nil || !strings.Contains(string(b), "media-worker") {
		t.Fatalf("unit воркера: %v", err)
	}
	if fi, err := os.Stat(filepath.Join(e.app, "media/sources")); err != nil || !fi.IsDir() {
		t.Fatalf("каталог исходников: %v", err)
	}
	if fi, err := os.Stat(filepath.Join(e.app, "media/hls")); err != nil || !fi.IsDir() {
		t.Fatalf("media/hls не создан: %v", err)
	}
	write(t, filepath.Join(e.app, ".env.worker"), "WORKER_DATABASE_URL=x\n")
	_ = os.Remove(e.log)
	if code, out := e.install(t, src); code != 0 {
		t.Fatalf("с .env.worker: %d\n%s", code, out)
	}
	calls, _ = os.ReadFile(e.log)
	if !strings.Contains(string(calls), "systemctl restart goanime-media-worker") {
		t.Errorf("воркер не перезапущен:\n%s", calls)
	}
	if fi, _ := os.Stat(filepath.Join(e.app, ".env.worker")); fi.Mode().Perm() != 0o600 {
		t.Errorf(".env.worker: %v", fi.Mode().Perm())
	}
}

// TestInstallAlertRules — ADR 0028: правила ставятся, только если Prometheus установлен и promtool их
// принял; reload — только при изменении; без Prometheus — сообщение, деплой успешен. Каталог состояния бэкапа.
func TestInstallAlertRules(t *testing.T) {
	e := newEnv(t)
	src := filepath.Join(e.root, "rel")
	rules := filepath.Join(e.root, "etc/prometheus/rules/goanime.yml")
	release(t, src, "v2", "good")
	code, out := e.install(t, src)
	if code != 0 || !strings.Contains(out, "Prometheus не установлен") {
		t.Fatalf("без Prometheus: %d\n%s", code, out)
	}
	if _, err := os.Stat(rules); err == nil {
		t.Fatal("правила установлены без Prometheus")
	}
	if st, err := os.Stat(filepath.Join(e.root, "state")); err != nil || st.Mode().Perm() != 0o750 {
		t.Fatalf("каталог состояния: %v %v", st, err)
	}
	if err := os.MkdirAll(filepath.Dir(rules), 0o755); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(e.root, "promtool-bad"), "")
	release(t, src, "v3", "good")
	if code, out := e.install(t, src); code != 0 || !strings.Contains(out, "не прошёл promtool") {
		t.Fatalf("promtool отказал: %d\n%s", code, out)
	}
	if _, err := os.Stat(rules); err == nil {
		t.Fatal("установлены непроверенные правила")
	}
	_ = os.Remove(filepath.Join(e.root, "promtool-bad"))
	_ = os.Truncate(e.log, 0)
	release(t, src, "v4", "good")
	if code, out := e.install(t, src); code != 0 {
		t.Fatalf("%d\n%s", code, out)
	}
	if b, _ := os.ReadFile(rules); string(b) != "groups: [] # v4\n" {
		t.Fatalf("правила: %q", b)
	}
	calls, _ := os.ReadFile(e.log)
	if !strings.Contains(string(calls), "promtool check rules deploy/monitoring/alerts.yml") || !strings.Contains(string(calls), "systemctl reload prometheus") {
		t.Fatalf("вызовы:\n%s", calls)
	}
	_ = os.Truncate(e.log, 0)
	release(t, src, "v4", "good")
	if code, _ := e.install(t, src); code != 0 {
		t.Fatal(code)
	}
	if calls, _ := os.ReadFile(e.log); strings.Contains(string(calls), "reload prometheus") {
		t.Fatal("reload без изменения правил")
	}
}

// Аудит 2026-11-23, С2 (ADR 0071): drop-in admin-сокета Caddy ставится до daemon-reload и только при изменении.
func TestInstallCaddyAdminSocketDropin(t *testing.T) {
	e := newEnv(t)
	dropin := filepath.Join(e.root, "etc/caddy.service.d/10-admin-socket.conf")
	src := filepath.Join(e.root, "rel")
	release(t, src, "v2", "good")
	code, out := e.install(t, src)
	if code != 0 || !strings.Contains(out, "admin API на unix-сокете") {
		t.Fatalf("код %d:\n%s", code, out)
	}
	if b, err := os.ReadFile(dropin); err != nil || !strings.Contains(string(b), "RuntimeDirectory=caddy") {
		t.Fatalf("drop-in не установлен: %v %q", err, b)
	}
	src3 := filepath.Join(e.root, "rel3")
	release(t, src3, "v3", "good")
	if code, out := e.install(t, src3); code != 0 || strings.Contains(out, "admin API на unix-сокете") {
		t.Fatalf("повторная установка без изменений: код %d:\n%s", code, out)
	}
}

func TestInstallCreatesAgeKeyFile(t *testing.T) {
	e := newEnv(t)
	src := filepath.Join(e.root, "rel-ok")
	release(t, src, "v2", "ok")
	write(t, filepath.Join(src, "scripts/smoke.sh"), "#!/bin/sh\nexit 0\n")
	code, out := e.install(t, src)
	if code != 0 {
		t.Fatalf("код %d:\n%s", code, out)
	}
	f := filepath.Join(e.root, "root/goanime-age.env")
	b, err := os.ReadFile(f)
	if err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(f)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Errorf("права %v, ждали 0600", info.Mode().Perm())
	}
	if !bytes.HasPrefix(b, []byte("APP_AGE_KEY=")) {
		t.Fatal("нет APP_AGE_KEY=")
	}
	val := bytes.TrimSpace(bytes.TrimPrefix(b, []byte("APP_AGE_KEY=")))
	if len(val) < 40 {
		t.Fatalf("ключ слишком короткий (len=%d)", len(val))
	}
	if bytes.Contains([]byte(out), val) {
		t.Fatal("значение ключа попало в вывод install.sh")
	}
	if !strings.Contains(out, "ключ не выводится") && !strings.Contains(out, filepath.Join("root", "goanime-age.env")) {
		// сообщение о создании без значения — допустимо любое из этих
		if !strings.Contains(out, "создан") {
			t.Errorf("нет подтверждения создания файла без секрета:\n%s", out)
		}
	}
}

func TestGoanimeServiceLoadsAgeKeyFile(t *testing.T) {
	b, err := os.ReadFile("../../deploy/server/goanime.service")
	if err != nil {
		t.Fatal(err)
	}
	s := string(b)
	if !strings.Contains(s, "EnvironmentFile=-/root/goanime-age.env") {
		t.Fatal("в goanime.service нет EnvironmentFile для /root/goanime-age.env")
	}
}
