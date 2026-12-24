package deploytest

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// TestMaintenanceWrapper — обёртка таймера: новый bin/admin — все три команды; старый (без «commands»,
// как после отката) — только cleanup, остальные пропускаются без ошибки; сбой команды — код 1.
func TestMaintenanceWrapper(t *testing.T) {
	dir := t.TempDir()
	log := filepath.Join(dir, "calls")
	fake := func(name, body string) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte("#!/bin/sh\n"+body), 0o755); err != nil {
			t.Fatal(err)
		}
		return p
	}
	newBin := fake("new", `[ "$1" = commands ] && { printf 'cleanup\naudit-purge\nretention-purge\nviews-purge\nposters-gc\navatars-gc\n'; exit 0; }; echo "$1" >> `+log+"\n")
	oldBin := fake("old", `case "$1" in cleanup) echo cleanup >> `+log+`;; *) echo usage >&2; exit 1;; esac`+"\n")
	badBin := fake("bad", `[ "$1" = commands ] && { printf 'cleanup\naudit-purge\n'; exit 0; }; [ "$1" = audit-purge ] && exit 1; echo "$1" >> `+log+"\n")
	run := func(bin string) (string, string, error) {
		_ = os.Remove(log)
		cmd := exec.Command("sh", "../../deploy/server/maintenance.sh")
		cmd.Env = []string{"ADMIN_BIN=" + bin, "PATH=" + os.Getenv("PATH")}
		out, err := cmd.CombinedOutput()
		calls, _ := os.ReadFile(log)
		return string(out), strings.TrimSpace(string(calls)), err
	}
	if _, calls, err := run(newBin); err != nil || calls != "cleanup\naudit-purge\nretention-purge\nviews-purge\nposters-gc\navatars-gc" {
		t.Fatalf("новый: %v %q", err, calls)
	}
	if out, calls, err := run(oldBin); err != nil || calls != "cleanup" || !strings.Contains(out, "пропуск audit-purge") || !strings.Contains(out, "пропуск posters-gc") || !strings.Contains(out, "пропуск avatars-gc") || !strings.Contains(out, "пропуск retention-purge") {
		t.Fatalf("старый: %v %q %s", err, calls, out)
	}
	if out, calls, err := run(badBin); err == nil || calls != "cleanup" || !strings.Contains(out, "пропуск posters-gc") || !strings.Contains(out, "пропуск avatars-gc") {
		t.Fatalf("сбой: %v %q %s", err, calls, out)
	}
}

// TestMaintenanceUnits — таймер по ночи Якутска, сервис через обёртку вне релиза и от владельца постеров.
func TestMaintenanceUnits(t *testing.T) {
	read := func(n string) string {
		b, err := os.ReadFile("../../deploy/server/" + n)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	tm, sv := read("goanime-maintenance.timer"), read("goanime-maintenance.service")
	for _, w := range []string{"OnCalendar=*-*-* 04:30:00 Asia/Yakutsk", "Persistent=true"} {
		if !strings.Contains(tm, w) {
			t.Errorf("таймер: нет %q", w)
		}
	}
	for _, w := range []string{"ExecStart=/usr/local/lib/goanime/maintenance.sh", "User=goanime", "ReadWritePaths=/opt/anime_go/media/uploads", "APP_POSTER_UPLOAD_DIR=/opt/anime_go/media/uploads/posters", "APP_AVATAR_UPLOAD_DIR=/opt/anime_go/media/uploads/avatars", "APP_FRAME_UPLOAD_DIR=/opt/anime_go/media/uploads/frames",
		"Environment=AUDIT_RETENTION_DAYS=365", "Environment=RETENTION_COMMENT_DELETED_DAYS=30", "Environment=RETENTION_COMMENT_REPORT_DAYS=365",
		"Environment=RETENTION_FEEDBACK_DAYS=365", "Environment=RETENTION_FEEDBACK_SPAM_DAYS=30", "Environment=RETENTION_APPEAL_DAYS=365", "Environment=RETENTION_NOTIFICATION_READ_DAYS=90", "Environment=RETENTION_BATCH=500",
		"Environment=RETENTION_INACTIVE_ACCOUNT_DAYS=730", "Environment=RETENTION_INACTIVE_WARNING_DAYS=30", "Environment=RETENTION_INACTIVE_WARN_LIMIT=100"} {
		if !strings.Contains(sv, w) {
			t.Errorf("сервис: нет %q", w)
		}
	}
}

// TestBackupUnits — таймер бэкапа (ADR 0028) до обслуживания, сервис вызывает scripts/backup.sh.
func TestBackupUnits(t *testing.T) {
	read := func(n string) string {
		b, err := os.ReadFile("../../deploy/server/" + n)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	tm, sv := read("goanime-backup.timer"), read("goanime-backup.service")
	for _, w := range []string{"OnCalendar=*-*-* 03:15:00 Asia/Yakutsk", "Persistent=true"} {
		if !strings.Contains(tm, w) {
			t.Errorf("таймер: нет %q", w)
		}
	}
	for _, w := range []string{"ExecStart=/bin/bash /opt/anime_go/scripts/backup.sh /opt/anime_go/backups",
		"BACKUP_STATUS_FILE=/var/lib/goanime/backup.prom", "ReadWritePaths=/opt/anime_go/backups /var/lib/goanime", "After=docker.service"} {
		if !strings.Contains(sv, w) {
			t.Errorf("сервис: нет %q", w)
		}
	}
	cmp, err := os.ReadFile("../../docker-compose.yml")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(cmp), `log_statement=ddl`) {
		t.Fatal("в docker-compose.yml нет log_statement=ddl")
	}
}
