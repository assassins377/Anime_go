package deploytest

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// TestBackupIncludesPendingAvatars — аватары на проверке (ADR 0076) лежат в pending/ каталога аватаров и
// попадают в goanime-<UTC>.avatars.tar.gz вместе с одобренными; недописанные .tmp-* — нет.
func TestBackupIncludesPendingAvatars(t *testing.T) {
	root, backups, status := setupBackupRoot(t)
	ad := filepath.Join(root, "avatars")
	ok, pend := strings.Repeat("1", 32), strings.Repeat("2", 32)
	write(t, filepath.Join(ad, ok+".webp"), "img")
	write(t, filepath.Join(ad, "pending", pend+".webp"), "img")
	write(t, filepath.Join(ad, "pending", ".tmp-"+strings.Repeat("3", 32)), "partial")
	write(t, filepath.Join(ad, ".tmp-"+strings.Repeat("4", 32)), "partial")
	code, out := runBackup(t, root, backups, append(os.Environ(),
		"PATH="+filepath.Join(root, "bin")+":"+os.Getenv("PATH"),
		"POSTGRES_USER=u", "POSTGRES_DB=d", "BACKUP_STATUS_FILE="+status, "APP_MEDIA_DIR=", "MEDIA_DIR=",
		"AVATAR_DIR="+ad, "BACKUP_OFFSITE_ENV="+filepath.Join(root, "no-such-offsite.env"), "BACKUP_OFFSITE=0"))
	if code != 0 {
		t.Fatalf("бэкап: %d\n%s", code, out)
	}
	m, _ := filepath.Glob(filepath.Join(backups, "goanime-*.avatars.tar.gz"))
	if len(m) != 1 {
		t.Fatalf("архивов аватаров: %v\n%s", m, out)
	}
	list, err := exec.Command("tar", "-tzf", m[0]).Output()
	if err != nil {
		t.Fatal(err)
	}
	got := string(list)
	if !strings.Contains(got, "./"+ok+".webp") || !strings.Contains(got, "./pending/"+pend+".webp") {
		t.Fatalf("в архиве нет одобренного или заявки:\n%s", got)
	}
	if strings.Contains(got, ".tmp-") {
		t.Fatalf("в архив попали временные файлы:\n%s", got)
	}
}
