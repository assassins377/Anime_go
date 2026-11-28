package deploytest

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

func writeLastCopy(t *testing.T, backups string, dumpBytes int) int64 {
	t.Helper()
	if err := os.MkdirAll(backups, 0o755); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(backups, "goanime-20261127T000000Z.dump"), strings.Repeat("d", dumpBytes))
	write(t, filepath.Join(backups, "goanime-20261127T000000Z.dump.sha256"), "x")
	var n int64
	matches, err := filepath.Glob(filepath.Join(backups, "goanime-20261127T000000Z.*"))
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range matches {
		fi, err := os.Stat(p)
		if err != nil {
			t.Fatal(err)
		}
		n += fi.Size()
	}
	return n
}

// TestBackupDiskPreflightAborts — мало места: выход ≠ 0, метрика провала, новая копия не пишется (ADR 0082).
func TestBackupDiskPreflightAborts(t *testing.T) {
	root, backups, status := setupBackupRoot(t)
	size := writeLastCopy(t, backups, 1000)
	need := 3*size + 100
	env := backupScriptEnv(t, root, backups, status,
		"BACKUP_OFFSITE=0",
		"BACKUP_DISK_MARGIN=100",
		"BACKUP_DISK_AVAIL=2000", // меньше need
	)
	before, _ := filepath.Glob(filepath.Join(backups, "goanime-*.dump"))
	code, out := runBackup(t, root, backups, env)
	if code == 0 || !strings.Contains(out, "мало места") || !strings.Contains(out, "ПРОВАЛЕН") {
		t.Fatalf("ожидали прерванный бэкап (need=%d): %d\n%s", need, code, out)
	}
	after, _ := filepath.Glob(filepath.Join(backups, "goanime-*.dump"))
	if len(after) != len(before) {
		t.Fatalf("появились новые дампы: до %d после %d\n%s", len(before), len(after), out)
	}
	if metric(t, status, "goanime_backup_last_failure_timestamp_seconds") == "0" {
		t.Fatalf("нет метрики провала:\n%s", mustRead(t, status))
	}
}

// TestBackupDiskPreflightFormula — need = 3×size + запас; avail == need проходит, avail == need-1 — отказ.
func TestBackupDiskPreflightFormula(t *testing.T) {
	run := func(t *testing.T, availDelta int64) (int, string, int64) {
		t.Helper()
		root, backups, status := setupBackupRoot(t)
		size := writeLastCopy(t, backups, 1000)
		const margin = 10
		need := 3*size + margin
		env := backupScriptEnv(t, root, backups, status,
			"BACKUP_OFFSITE=0",
			"BACKUP_DISK_MARGIN=10",
			"BACKUP_DISK_AVAIL="+itoa(need+availDelta),
		)
		code, out := runBackup(t, root, backups, env)
		return code, out, need
	}
	if code, out, need := run(t, 0); code != 0 {
		t.Fatalf("при avail == need (%d) должны пройти: %d\n%s", need, code, out)
	}
	code, out, need := run(t, -1)
	if code == 0 || !strings.Contains(out, "нужно "+itoa(need)+" байт") {
		t.Fatalf("ожидали отказ с формулой %d: %d\n%s", need, code, out)
	}
}

func itoa(n int64) string { return strconv.FormatInt(n, 10) }

// TestBackupKeepDefaultRotatesTo3 — без BACKUP_KEEP остаётся 3 последних локальных копии (ADR 0082).
func TestBackupKeepDefaultRotatesTo3(t *testing.T) {
	root, backups, status := setupBackupRoot(t)
	env := backupScriptEnv(t, root, backups, status, "BACKUP_OFFSITE=0", "BACKUP_DISK_NEED=1", "BACKUP_DISK_AVAIL=1000000000")
	for i := 0; i < 4; i++ {
		if i > 0 {
			time.Sleep(1100 * time.Millisecond)
		}
		code, out := runBackup(t, root, backups, env)
		if code != 0 {
			t.Fatalf("бэкап %d: %d\n%s", i, code, out)
		}
	}
	dumps, err := filepath.Glob(filepath.Join(backups, "goanime-*.dump"))
	if err != nil {
		t.Fatal(err)
	}
	if len(dumps) != 3 {
		t.Fatalf("осталось %d копий, ждали 3: %v", len(dumps), dumps)
	}
}
