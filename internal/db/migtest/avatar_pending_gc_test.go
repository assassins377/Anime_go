package migtest

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// TestAdminAvatarsPendingGC — bin/admin avatars-gc (ADR 0079): удаляются только файлы в pending/
// без живой заявки старше суток (и старые .tmp-); свежий файл, файл с заявкой, симлинк и
// одобренный файл в корне остаются. В журнале — только когда что-то удалили. Заявка старше
// 7 суток не удаляется, её число печатается.
func TestAdminAvatarsPendingGC(t *testing.T) {
	ctx := context.Background()
	url := migratedAsOwner(t)
	bin := filepath.Join(t.TempDir(), "admin")
	if out, err := exec.Command("go", "build", "-o", bin, "../../../cmd/admin").CombinedOutput(); err != nil {
		t.Fatalf("сборка: %v\n%s", err, out)
	}
	if out, err := exec.Command(bin, "commands").Output(); err != nil || !strings.Contains(string(out), "avatars-gc\n") {
		t.Fatalf("commands: %v %q", err, out)
	}
	mdsn := asRole(t, url, migratorRole)
	mig, err := pgxpool.New(ctx, mdsn)
	if err != nil {
		t.Fatal(err)
	}
	defer mig.Close()

	live, orphan, fresh, tmp, stale := strings.Repeat("a", 32), strings.Repeat("b", 32), strings.Repeat("c", 32), strings.Repeat("d", 32), strings.Repeat("e", 32)
	if _, err := mig.Exec(ctx, `INSERT INTO viewer_users (email, password_hash, avatar_pending_key, avatar_pending_at) VALUES
		('live-gc@example.com', '$argon2id$x', $1, now() - interval '2 days'),
		('stale-gc@example.com', '$argon2id$x', $2, now() - interval '8 days')`, live, stale); err != nil {
		t.Fatal(err)
	}

	root := t.TempDir()
	pend := filepath.Join(root, "pending")
	if err := os.Mkdir(pend, 0o750); err != nil {
		t.Fatal(err)
	}
	old, now := time.Now().Add(-25*time.Hour), time.Now()
	write := func(dir, name string, mt time.Time) {
		t.Helper()
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte("img"), 0o640); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(p, mt, mt); err != nil {
			t.Fatal(err)
		}
	}
	write(pend, live+".webp", old)
	write(pend, orphan+".webp", old)
	write(pend, fresh+".webp", now)
	write(pend, stale+".webp", old)
	write(pend, ".tmp-"+tmp, old)
	write(pend, "keep.txt", old)
	write(root, orphan+".webp", old) // одобренный в корне — не трогать
	target := filepath.Join(root, "secret.webp")
	if err := os.WriteFile(target, []byte("secret"), 0o640); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, filepath.Join(pend, strings.Repeat("f", 32)+".webp")); err != nil {
		t.Fatal(err)
	}

	gc := func(env ...string) string {
		t.Helper()
		cmd := exec.Command(bin, "avatars-gc")
		cmd.Env = append([]string{"MIGRATE_DATABASE_URL=" + mdsn, "USER=tester"}, env...)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("avatars-gc: %v\n%s", err, out)
		}
		return string(out)
	}
	if out := gc(); !strings.Contains(out, "пропуск") {
		t.Fatalf("без каталога: %s", out)
	}
	out := gc("APP_AVATAR_UPLOAD_DIR=" + root)
	if !strings.Contains(out, "удалено файлов без заявки (старше 24h0m0s): 2") {
		t.Fatalf("ждали 2 удаления: %s", out)
	}
	if !strings.Contains(out, "заявок в очереди старше 168h0m0s: 1") {
		t.Fatalf("ждали 1 застрявшую заявку: %s", out)
	}
	if strings.Contains(out, orphan+".webp") || strings.Contains(out, "example.com") {
		t.Fatalf("в выводе не должно быть имён файлов и почты: %s", out)
	}
	want := map[string]bool{
		filepath.Join(pend, live+".webp"):                    true,
		filepath.Join(pend, orphan+".webp"):                  false,
		filepath.Join(pend, fresh+".webp"):                   true,
		filepath.Join(pend, stale+".webp"):                   true,
		filepath.Join(pend, ".tmp-"+tmp):                     false,
		filepath.Join(pend, "keep.txt"):                      true,
		filepath.Join(pend, strings.Repeat("f", 32)+".webp"): true,
		filepath.Join(root, orphan+".webp"):                  true,
		target:                                               true,
	}
	for p, keep := range want {
		_, err := os.Lstat(p)
		if (err == nil) != keep {
			t.Errorf("%s: есть=%v, ждали %v", p, err == nil, keep)
		}
	}
	if b, err := os.ReadFile(target); err != nil || string(b) != "secret" {
		t.Fatalf("цель симлинка: %q %v", b, err)
	}
	if !strings.Contains(out, orphan+".webp") {
		// stdout — только счётчики, имён нет
	}

	gc("APP_AVATAR_UPLOAD_DIR=" + root) // повтор — нечего удалять, без второй записи
	var n int
	var det string
	if err := mig.QueryRow(ctx, `SELECT count(*), max(details::text) FROM admin_audit_log WHERE action = 'viewer.avatar_pending_gc' AND actor = 'cli:tester'`).Scan(&n, &det); err != nil || n != 1 {
		t.Fatalf("журнал viewer.avatar_pending_gc: n=%d %s %v", n, det, err)
	}
	if !strings.Contains(det, orphan) || !strings.Contains(det, "deleted") || (!strings.Contains(det, "2")) {
		t.Fatalf("детали журнала: %s", det)
	}
}
