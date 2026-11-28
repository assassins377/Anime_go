package deploytest

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func readDeploy(t *testing.T, n string) string {
	t.Helper()
	b, err := os.ReadFile("../../deploy/server/" + n)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// TestRestoreTestUnits — еженедельный таймер после бэкапа и обслуживания, сервис как у бэкапа.
func TestRestoreTestUnits(t *testing.T) {
	tm, sv := readDeploy(t, "goanime-restore-test.timer"), readDeploy(t, "goanime-restore-test.service")
	for _, w := range []string{"OnCalendar=Sun *-*-* 05:30:00 Asia/Yakutsk", "RandomizedDelaySec=10min", "Persistent=true"} {
		if !strings.Contains(tm, w) {
			t.Errorf("таймер: нет %q", w)
		}
	}
	for _, w := range []string{
		"Type=oneshot",
		"After=docker.service",
		"Requires=docker.service",
		"ExecStart=/bin/bash /opt/anime_go/scripts/run-restore-test.sh /opt/anime_go/backups",
		"RESTORE_TEST_STATUS_FILE=/var/lib/goanime/restore-test.prom",
		"RESTORE_TEST_TEXTFILE_DIR=/var/lib/node_exporter/textfile",
		"RESTORE_TMPDIR=/opt/anime_go/backups/.tmp",
		"BACKUP_TMPDIR=/opt/anime_go/backups/.tmp",
		"Nice=10",
		"IOSchedulingClass=idle",
		"ReadWritePaths=/opt/anime_go/backups /var/lib/goanime /var/lib/node_exporter/textfile",
		"NoNewPrivileges=true",
		"PrivateTmp=true",
	} {
		if !strings.Contains(sv, w) {
			t.Errorf("сервис: нет %q", w)
		}
	}
	if strings.Contains(sv, "Conflicts=goanime-backup") {
		t.Error("Conflicts= остановил бы идущий бэкап")
	}
	if strings.Contains(sv, "EnvironmentFile=-/root/goanime-smtp.env") || strings.Contains(sv, "goanime-s3.env") {
		t.Error("unit не должен подключать почтовые или S3-секреты")
	}
	if strings.Contains(sv, "\nUser=") {
		t.Error("ожидали того же пользователя, что у бэкапа (процесс от root)")
	}
}

// TestRestoreTestUnitsAnalyze — календарь и systemd-analyze verify (предупреждения допустимы).
func TestRestoreTestUnitsAnalyze(t *testing.T) {
	sa, err := exec.LookPath("systemd-analyze")
	if err != nil {
		t.Skip("нет systemd-analyze")
	}
	cal, err := exec.Command(sa, "calendar", "Sun *-*-* 05:30:00 Asia/Yakutsk").CombinedOutput()
	if err != nil || !strings.Contains(string(cal), "Normalized form: Sun *-*-* 05:30:00 Asia/Yakutsk") {
		t.Fatalf("календарь: %v\n%s", err, cal)
	}
	cmd := exec.Command(sa, "verify",
		"../../deploy/server/goanime-restore-test.service",
		"../../deploy/server/goanime-restore-test.timer")
	out, err := cmd.CombinedOutput()
	// В песочнице часто нет docker.service — это предупреждение, не ошибка файла unit.
	if err != nil && !strings.Contains(string(out), "Unit docker.service not found") {
		t.Fatalf("verify: %v\n%s", err, out)
	}
}

// TestDeployShipsRunRestoreTest — deploy.sh кладёт scripts/run-restore-test.sh в релиз.
func TestDeployShipsRunRestoreTest(t *testing.T) {
	b, err := os.ReadFile("../../deploy/server/deploy.sh")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), "scripts/run-restore-test.sh") {
		t.Fatal("deploy.sh не копирует scripts/run-restore-test.sh в релиз")
	}
}

func setupRestoreRun(t *testing.T) (root, backups, status, textfile string, env []string) {
	t.Helper()
	root = t.TempDir()
	src, err := os.ReadFile("../../scripts/run-restore-test.sh")
	if err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(root, "scripts/run-restore-test.sh"), string(src))
	backups = filepath.Join(root, "backups")
	status = filepath.Join(root, "state/restore-test.prom")
	textfile = filepath.Join(root, "textfile")
	if err := os.MkdirAll(backups, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(textfile, 0o755); err != nil {
		t.Fatal(err)
	}
	env = append(os.Environ(),
		"RESTORE_TEST_STATUS_FILE="+status,
		"RESTORE_TEST_TEXTFILE_DIR="+textfile,
		"RESTORE_TMPDIR="+filepath.Join(backups, ".tmp"),
		"BACKUP_TMPDIR="+filepath.Join(backups, ".tmp"),
		"BACKUP_LOCK_FILE="+filepath.Join(backups, ".tmp/goanime-job.lock"),
	)
	return root, backups, status, textfile, env
}

func writeDumpSet(t *testing.T, backups, stamp string, mediaBytes int) string {
	t.Helper()
	dump := filepath.Join(backups, "goanime-"+stamp+".dump")
	write(t, dump, "dump")
	write(t, dump+".sha256", "x")
	if mediaBytes > 0 {
		if err := os.WriteFile(dump[:len(dump)-5]+".media.tar", make([]byte, mediaBytes), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dump
}

func runRestoreSchedule(t *testing.T, root, backups string, env []string) (int, string) {
	t.Helper()
	cmd := exec.Command("bash", filepath.Join(root, "scripts/run-restore-test.sh"), backups)
	cmd.Dir = root
	cmd.Env = env
	out, _ := cmd.CombinedOutput()
	return cmd.ProcessState.ExitCode(), string(out)
}

func metric(t *testing.T, path, name string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(string(b), "\n") {
		fs := strings.Fields(line)
		if len(fs) == 2 && fs[0] == name {
			return fs[1]
		}
	}
	t.Fatalf("нет метрики %s в %s:\n%s", name, path, b)
	return ""
}

// TestRunRestoreTestPicksNewestDump — берётся самый новый дамп, при успехе пишутся метрики и копия textfile.
func TestRunRestoreTestPicksNewestDump(t *testing.T) {
	root, backups, status, textfile, env := setupRestoreRun(t)
	writeDumpSet(t, backups, "20261101T000000Z", 0)
	newDump := writeDumpSet(t, backups, "20261128T033343Z", 0)
	write(t, filepath.Join(root, "scripts/restore-test.sh"), "#!/bin/bash\nset -e\necho \"CHECKED $1\"\nexit 0\n")
	// Запас места: маленький need, чтобы не зависеть от df хоста.
	env = append(env, "RESTORE_TEST_DISK_NEED=1", "RESTORE_TEST_DISK_AVAIL=1000000000")
	code, out := runRestoreSchedule(t, root, backups, env)
	if code != 0 || !strings.Contains(out, "CHECKED "+newDump) || !strings.Contains(out, "restore-test: OK") {
		t.Fatalf("код %d\n%s", code, out)
	}
	if metric(t, status, "goanime_restore_test_last_failure_timestamp_seconds") != "0" {
		t.Errorf("провал не должен быть записан:\n%s", mustRead(t, status))
	}
	if metric(t, status, "goanime_restore_test_last_success_timestamp_seconds") == "0" {
		t.Fatal("нет времени успеха")
	}
	age := metric(t, status, "goanime_restore_test_dump_age_seconds")
	if age == "" || age[0] == '-' {
		t.Errorf("странный возраст дампа %s", age)
	}
	cp := filepath.Join(textfile, "goanime_restore_test.prom")
	if _, err := os.Stat(cp); err != nil {
		t.Fatalf("нет копии textfile: %v", err)
	}
}

// TestRunRestoreTestFailureMetric — провал restore-test.sh сохраняет метрику провала, успех не затирает прежний.
func TestRunRestoreTestFailureMetric(t *testing.T) {
	root, backups, status, _, env := setupRestoreRun(t)
	writeDumpSet(t, backups, "20261128T033343Z", 0)
	write(t, filepath.Join(root, "scripts/restore-test.sh"), "#!/bin/bash\necho FAIL >&2\nexit 1\n")
	env = append(env, "RESTORE_TEST_DISK_NEED=1", "RESTORE_TEST_DISK_AVAIL=1000000000")
	// Сначала успех, потом провал — success сохраняется, failure новее.
	write(t, status, "goanime_restore_test_last_success_timestamp_seconds 100\ngoanime_restore_test_last_failure_timestamp_seconds 0\ngoanime_restore_test_last_duration_seconds 1\ngoanime_restore_test_dump_age_seconds 2\n")
	code, out := runRestoreSchedule(t, root, backups, env)
	if code == 0 {
		t.Fatalf("ожидали провал:\n%s", out)
	}
	if metric(t, status, "goanime_restore_test_last_success_timestamp_seconds") != "100" {
		t.Errorf("успех затёрт:\n%s", mustRead(t, status))
	}
	fail := metric(t, status, "goanime_restore_test_last_failure_timestamp_seconds")
	if fail == "0" || fail == "100" {
		t.Errorf("нет нового провала: %s", fail)
	}
}

// TestRunRestoreTestSkipsWhenDiskLow — мало места: пропуск (код 2), метрика last_skip, не last_failure (ADR 0082).
func TestRunRestoreTestSkipsWhenDiskLow(t *testing.T) {
	root, backups, status, _, env := setupRestoreRun(t)
	writeDumpSet(t, backups, "20261128T033343Z", 1024)
	write(t, filepath.Join(root, "scripts/restore-test.sh"), "#!/bin/bash\necho RAN >&2\nexit 0\n")
	write(t, status, "goanime_restore_test_last_success_timestamp_seconds 100\ngoanime_restore_test_last_failure_timestamp_seconds 0\ngoanime_restore_test_last_duration_seconds 1\ngoanime_restore_test_dump_age_seconds 2\ngoanime_restore_test_last_skip_timestamp_seconds 0\n")
	env = append(env, "RESTORE_TEST_DISK_AVAIL=100", "RESTORE_TEST_DISK_NEED=1000")
	code, out := runRestoreSchedule(t, root, backups, env)
	if code != 2 || !strings.Contains(out, "мало места") || strings.Contains(out, "RAN") {
		t.Fatalf("код %d (ждали 2)\n%s", code, out)
	}
	if metric(t, status, "goanime_restore_test_last_failure_timestamp_seconds") != "0" {
		t.Fatalf("пропуск не должен писать провал:\n%s", mustRead(t, status))
	}
	if metric(t, status, "goanime_restore_test_last_success_timestamp_seconds") != "100" {
		t.Fatalf("успех затёрт:\n%s", mustRead(t, status))
	}
	if metric(t, status, "goanime_restore_test_last_skip_timestamp_seconds") == "0" {
		t.Fatalf("нет метрики пропуска:\n%s", mustRead(t, status))
	}
}

// TestRunRestoreTestNoDump — нет дампа: провал и метрика, без вызова restore-test.sh.
func TestRunRestoreTestNoDump(t *testing.T) {
	root, backups, status, _, env := setupRestoreRun(t)
	write(t, filepath.Join(root, "scripts/restore-test.sh"), "#!/bin/bash\necho RAN >&2\nexit 0\n")
	code, out := runRestoreSchedule(t, root, backups, env)
	if code == 0 || !strings.Contains(out, "нет goanime-*.dump") || strings.Contains(out, "RAN") {
		t.Fatalf("код %d\n%s", code, out)
	}
	if metric(t, status, "goanime_restore_test_last_failure_timestamp_seconds") == "0" {
		t.Fatal("нет метрики провала")
	}
}

// TestRunRestoreTestLockWaitsForBackup — общий flock с backup: restore-test ждёт и затем проходит.
func TestRunRestoreTestLockWaitsForBackup(t *testing.T) {
	root, backups, status, _, env := setupRestoreRun(t)
	writeDumpSet(t, backups, "20261128T033343Z", 0)
	write(t, filepath.Join(root, "scripts/restore-test.sh"), "#!/bin/bash\necho CHECKED >&2\nexit 0\n")
	lock := filepath.Join(backups, ".tmp/goanime-job.lock")
	if err := os.MkdirAll(filepath.Dir(lock), 0o700); err != nil {
		t.Fatal(err)
	}
	// Держим блокировку ~0,6 с, затем отпускаем — скрипт с timeout 2 с должен дождаться.
	holder := exec.Command("bash", "-c", "exec 9>'"+lock+"'; flock 9; sleep 0.6")
	if err := holder.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = holder.Process.Kill(); _ = holder.Wait() }()
	time.Sleep(150 * time.Millisecond)
	env = append(env, "RESTORE_TEST_DISK_NEED=1", "RESTORE_TEST_DISK_AVAIL=1000000000", "RESTORE_TEST_LOCK_TIMEOUT=2")
	code, out := runRestoreSchedule(t, root, backups, env)
	if code != 0 || !strings.Contains(out, "CHECKED") {
		t.Fatalf("не дождались блокировки: %d\n%s", code, out)
	}
	if metric(t, status, "goanime_restore_test_last_success_timestamp_seconds") == "0" {
		t.Fatal("нет успеха после ожидания flock")
	}
}

func mustRead(t *testing.T, p string) string {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}
