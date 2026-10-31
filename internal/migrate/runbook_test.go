package migrate

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// Runbook'и описывают правила production так же, как Guard: down — с полным подтверждением,
// reset/seed — запрещены всегда. Каноническое описание — backup-restore.md#migrate-prod.
func TestRunbooksMatchGuardInProduction(t *testing.T) {
	full := func(cmd string) GuardInput {
		return GuardInput{Cmd: cmd, AppEnv: "production", Force: true, ConfirmEnv: "production",
			ConfirmDB: "goanime", DBName: "goanime", DBUser: "goanime_migrator"}
	}
	if err := Guard(full("down")); err != nil {
		t.Fatalf("Guard должен разрешать down в production с подтверждением: %v", err)
	}
	for _, c := range []string{"reset", "seed"} {
		if Guard(full(c)) == nil {
			t.Fatalf("Guard должен запрещать %s в production", c)
		}
	}

	files, _ := filepath.Glob("../../docs/runbooks/*.md")
	if len(files) == 0 {
		t.Fatal("нет docs/runbooks/*.md")
	}
	// Утверждение «down запрещён в production» (в одной фразе) противоречит Guard.
	downForbidden := regexp.MustCompile("(?i)down`?[^.|\\n]*(запрещ|forbidden)[^.|\\n]*(prod|production)|(prod|production)[^.|\\n]*down`?[^.|\\n]*(запрещ|forbidden)")
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for i, line := range strings.Split(string(b), "\n") {
			if m := downForbidden.FindString(line); m != "" && !strings.Contains(m, "reset") && !strings.Contains(m, "seed") {
				t.Errorf("%s:%d утверждает, что down запрещён в production: %q", filepath.Base(f), i+1, m)
			}
		}
	}

	b, err := os.ReadFile("../../docs/runbooks/backup-restore.md")
	if err != nil {
		t.Fatal(err)
	}
	s := string(b)
	i := strings.Index(s, `id="migrate-prod"`)
	if i < 0 {
		t.Fatal("нет канонического раздела #migrate-prod в backup-restore.md")
	}
	sec := s[i:]
	if j := strings.Index(sec, "\n## "); j > 0 {
		sec = sec[:j]
	}
	for _, want := range []string{"`reset`, `seed`", "**запрещено всегда**", "--force --confirm-env=production --confirm-db=", "ровно одну версию", "goanime_app"} {
		if !strings.Contains(sec, want) {
			t.Errorf("раздел #migrate-prod: нет %q", want)
		}
	}
	d, err := os.ReadFile("../../docs/runbooks/deploy-test-server.md")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(d), "backup-restore.md#migrate-prod") {
		t.Error("deploy-test-server.md не ссылается на backup-restore.md#migrate-prod")
	}
}
