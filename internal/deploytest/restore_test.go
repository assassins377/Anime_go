package deploytest

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// fakeDocker имитирует `docker compose exec -T db psql|pg_restore`: базы — файлы в $STATE,
// таблицы — $FAKE_TABLES (источник) и $FAKE_RESTORED_TABLES (копия), сигнатуры — $FAKE_SIG_<db>.
const fakeDocker = `#!/usr/bin/env bash
echo "$*" >> "$STATE/calls.log"
db=""; sql=""
while [ $# -gt 0 ]; do
  case "$1" in
    -d) db=$2; shift;;
    -c) sql="$sql;$2"; shift;;
    pg_restore) cat >/dev/null; [ -n "${FAKE_FAIL_RESTORE:-}" ] && { echo "pg_restore: error: сбой" >&2; exit 1; }; exit 0;;
  esac
  shift
done
case "$sql" in
  *"CREATE DATABASE"*) touch "$STATE/db_goanime_restore_test";;
  *"DROP DATABASE"*) rm -f "$STATE/db_goanime_restore_test";;
esac
case "$sql" in
  *pg_tables*) if [ "$db" = goanime_restore_test ]; then printf '%s\n' ${FAKE_RESTORED_TABLES:-$FAKE_TABLES}; else printf '%s\n' $FAKE_TABLES; fi;;
  *md5*) if [ "$db" = goanime_restore_test ] && [ -n "${FAKE_SIG_DIFF:-}" ]; then echo "5 bbb"; else echo "5 aaa"; fi;;
  *goose_db_version*) echo 6;;
esac
exit 0
`

type restoreEnv struct{ dir, state string }

func newRestoreEnv(t *testing.T) restoreEnv {
	if _, err := exec.LookPath("sha256sum"); err != nil {
		t.Skip("нет sha256sum")
	}
	d := t.TempDir()
	e := restoreEnv{dir: d, state: filepath.Join(d, "state")}
	_ = os.MkdirAll(e.state, 0o755)
	write(t, filepath.Join(d, "bin/docker"), fakeDocker)
	write(t, filepath.Join(d, "x.dump"), "dump")
	out, err := exec.Command("bash", "-c", "cd "+d+" && sha256sum x.dump > x.dump.sha256").CombinedOutput()
	if err != nil {
		t.Fatal(string(out))
	}
	return e
}

func (e restoreEnv) run(t *testing.T, env ...string) (int, string) {
	t.Helper()
	cmd := exec.Command("bash", "../../scripts/restore-test.sh", filepath.Join(e.dir, "x.dump"))
	cmd.Env = append(os.Environ(), append([]string{"PATH=" + filepath.Join(e.dir, "bin") + ":" + os.Getenv("PATH"),
		"STATE=" + e.state, "POSTGRES_USER=u", "POSTGRES_DB=goanime", "RESTORE_SMOKE=0",
		"FAKE_TABLES=anime anime_genres anime_relations episodes goose_db_version"}, env...)...)
	out, _ := cmd.CombinedOutput()
	return cmd.ProcessState.ExitCode(), string(out)
}

func (e restoreEnv) tempDBExists() bool {
	_, err := os.Stat(filepath.Join(e.state, "db_goanime_restore_test"))
	return err == nil
}

func TestRestoreTestScript(t *testing.T) {
	for _, c := range []struct {
		name    string
		env     []string
		code    int
		want    string
		created bool // временная БД создавалась (и должна быть удалена)
	}{
		{"успех, все таблицы из схемы", nil, 0, "anime_relations", true},
		{"сбой pg_restore", []string{"FAKE_FAIL_RESTORE=1"}, 1, "сбой", true},
		{"намеренный сбой после CREATE", []string{"RESTORE_TEST_FAIL_AT=restore"}, 1, "намеренный сбой", true},
		{"в копии нет таблицы", []string{"FAKE_RESTORED_TABLES=anime anime_genres episodes goose_db_version"}, 1, "набор таблиц различается", true},
		{"в копии лишняя таблица", []string{"FAKE_RESTORED_TABLES=anime anime_genres anime_relations episodes extra goose_db_version"}, 1, "набор таблиц различается", true},
		{"содержимое различается", []string{"FAKE_SIG_DIFF=1"}, 1, "РАЗЛИЧИЕ", true},
	} {
		t.Run(c.name, func(t *testing.T) {
			e := newRestoreEnv(t)
			code, out := e.run(t, c.env...)
			if code != c.code || !strings.Contains(out, c.want) {
				t.Fatalf("код %d, want %d, нет %q:\n%s", code, c.code, c.want, out)
			}
			if e.tempDBExists() {
				t.Fatalf("временная БД осталась:\n%s", out)
			}
			calls, _ := os.ReadFile(filepath.Join(e.state, "calls.log"))
			if c.created && strings.Count(string(calls), "DROP DATABASE IF EXISTS goanime_restore_test") < 2 {
				t.Errorf("нет финального DROP:\n%s", calls)
			}
			if c.code == 0 {
				for _, tbl := range []string{"anime_relations", "goose_db_version", "episodes"} {
					if !strings.Contains(out, tbl) {
						t.Errorf("таблица %s не сравнивалась", tbl)
					}
				}
			}
		})
	}
}

func TestRestoreTestInterrupted(t *testing.T) {
	e := newRestoreEnv(t)
	// pg_restore «зависает» — скрипт получает TERM, временная БД всё равно удаляется.
	write(t, filepath.Join(e.dir, "bin/docker"), strings.Replace(fakeDocker, `pg_restore) cat >/dev/null;`, `pg_restore) touch "$STATE/restoring"; sleep 3;`, 1))
	cmd := exec.Command("bash", "../../scripts/restore-test.sh", filepath.Join(e.dir, "x.dump"))
	cmd.Env = append(os.Environ(), "PATH="+filepath.Join(e.dir, "bin")+":"+os.Getenv("PATH"), "STATE="+e.state,
		"POSTGRES_USER=u", "POSTGRES_DB=goanime", "RESTORE_SMOKE=0", "FAKE_TABLES=anime")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 100; i++ {
		if _, err := os.Stat(filepath.Join(e.state, "restoring")); err == nil {
			break
		}
		exec.Command("sleep", "0.1").Run()
	}
	_ = cmd.Process.Signal(os.Interrupt)
	_ = cmd.Wait()
	if e.tempDBExists() {
		t.Fatal("после INT временная БД осталась")
	}
}

// Список таблиц не зашит в скрипт — берётся из схемы (иначе новая таблица выпадает из проверки).
func TestRestoreTestNoHardcodedTables(t *testing.T) {
	b, err := os.ReadFile("../../scripts/restore-test.sh")
	if err != nil {
		t.Fatal(err)
	}
	s := string(b)
	for _, tbl := range []string{"genres", "studios", "anime_genres", "anime_studios", "anime_relations", "episodes"} {
		if strings.Contains(s, tbl) {
			t.Errorf("в restore-test.sh зашито имя таблицы %q", tbl)
		}
	}
	if !strings.Contains(s, "pg_tables") || !strings.Contains(s, "trap cleanup EXIT") {
		t.Error("нет списка таблиц из pg_tables или trap cleanup EXIT")
	}
}
