package deploytest

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"goanime/internal/metrics"
)

// TestBackupStatusFile — L3 O4 (ADR 0028): scripts/backup.sh пишет состояние для метрик: успех — время
// и размер; провал — время провала, время успеха сохраняется; файл разбирает metrics.ReadBackupStatus.
func TestBackupStatusFile(t *testing.T) {
	root := t.TempDir()
	src, err := os.ReadFile("../../scripts/backup.sh")
	if err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(root, "scripts/backup.sh"), string(src))
	write(t, filepath.Join(root, "bin/docker"), "#!/usr/bin/env bash\n[ -n \"${FAKE_FAIL:-}\" ] && { echo 'pg_dump: сбой' >&2; exit 1; }\necho DUMPDATA\n")
	status := filepath.Join(root, "state/backup.prom")
	run := func(env ...string) (int, string) {
		cmd := exec.Command("bash", filepath.Join(root, "scripts/backup.sh"), filepath.Join(root, "backups"))
		cmd.Env = append(os.Environ(), append([]string{"PATH=" + filepath.Join(root, "bin") + ":" + os.Getenv("PATH"),
			"POSTGRES_USER=u", "POSTGRES_DB=d", "BACKUP_STATUS_FILE=" + status, "APP_MEDIA_DIR=", "MEDIA_DIR=",
			"BACKUP_OFFSITE_ENV=" + filepath.Join(root, "no-such-offsite.env"), "BACKUP_OFFSITE=0"}, env...)...)
		out, _ := cmd.CombinedOutput()
		return cmd.ProcessState.ExitCode(), string(out)
	}
	before := time.Now().Unix()
	if code, out := run(); code != 0 {
		t.Fatalf("бэкап: %d\n%s", code, out)
	}
	st := metrics.ReadBackupStatus(status, time.Now())
	if !st.OK || st.LastSuccess < float64(before) || st.LastFailure != 0 || st.SizeBytes <= 0 {
		t.Fatalf("после успеха: %+v", st)
	}
	fi, _ := os.Stat(status)
	if fi.Mode().Perm() != 0o644 {
		t.Fatalf("права %v", fi.Mode().Perm())
	}
	if m, _ := filepath.Glob(status + ".part"); len(m) != 0 {
		t.Fatal("остался .part")
	}
	ok := st.LastSuccess
	time.Sleep(1100 * time.Millisecond)
	code, out := run("FAKE_FAIL=1")
	if code == 0 || !strings.Contains(out, "ПРОВАЛЕН") {
		t.Fatalf("провал не замечен: %d\n%s", code, out)
	}
	st = metrics.ReadBackupStatus(status, time.Now())
	if !st.OK || st.LastSuccess != ok || st.LastFailure <= ok {
		t.Fatalf("после провала: %+v (успех был %v)", st, ok)
	}
	// Провал без прежнего файла: успех 0 → метрика времени не публикуется (status_up=0, алерт).
	_ = os.Remove(status)
	run("FAKE_FAIL=1")
	if st := metrics.ReadBackupStatus(status, time.Now()); st.OK {
		t.Fatalf("без успешной копии: %+v", st)
	}
}
