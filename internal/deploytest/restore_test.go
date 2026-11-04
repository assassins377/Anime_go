package deploytest

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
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
name=$(printf '%s' "$sql" | grep -oE 'DATABASE (IF EXISTS )?[a-z0-9_]+' | awk '{print $NF}' | head -1)
case "$sql" in
  *"CREATE DATABASE"*)
    if [ -e "$STATE/db_$name" ] || [ -n "${FAKE_CREATE_FAIL:-}" ]; then echo "ERROR: database \"$name\" already exists" >&2; exit 1; fi
    touch "$STATE/db_$name";;
  *"DROP DATABASE"*) rm -f "$STATE/db_$name";;
esac
case "$sql" in
  *poster_key*) printf '%s\n' ${FAKE_POSTER_KEYS:-};;
  *media_sources*) printf '%s\n' "${FAKE_MEDIA_KEYS:-}" | tr ';' '\n';;
  *pg_tables*) if [ "${db#goanime_restore_test}" != "$db" ]; then printf '%s\n' ${FAKE_RESTORED_TABLES:-$FAKE_TABLES}; else printf '%s\n' $FAKE_TABLES; fi;;
  *md5*) if [ "${db#goanime_restore_test}" != "$db" ] && [ -n "${FAKE_SIG_DIFF:-}" ]; then echo "5 bbb"; else echo "5 aaa"; fi;;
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

// tempDBExists — осталась ли временная БД скрипта (уникальное имя goanime_restore_test_*).
func (e restoreEnv) tempDBExists() bool {
	m, _ := filepath.Glob(filepath.Join(e.state, "db_goanime_restore_test_*"))
	return len(m) > 0
}

var tempNameRe = regexp.MustCompile(`CREATE DATABASE (goanime_restore_test_[0-9]{8}t[0-9]{6}z_[0-9]+_[0-9a-f]{8})\b`)

// createdNames — имена БД из вызовов CREATE DATABASE.
func (e restoreEnv) createdNames(t *testing.T) []string {
	t.Helper()
	calls, _ := os.ReadFile(filepath.Join(e.state, "calls.log"))
	var out []string
	for _, m := range tempNameRe.FindAllStringSubmatch(string(calls), -1) {
		out = append(out, m[1])
	}
	return out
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
			names := e.createdNames(t)
			if len(names) != 1 || len(names[0]) > 63 {
				t.Fatalf("ожидалось одно уникальное имя ≤63 символов: %v\n%s", names, calls)
			}
			if c.created && strings.Count(string(calls), "DROP DATABASE IF EXISTS "+names[0]+" ") != 1 {
				t.Errorf("нет финального DROP своей БД:\n%s", calls)
			}
			if i, j := strings.Index(string(calls), "DROP DATABASE"), strings.Index(string(calls), "CREATE DATABASE"); i >= 0 && i < j {
				t.Errorf("DROP до CREATE:\n%s", calls)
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

// Имя занято (CREATE падает) — скрипт завершается с ошибкой и ничего не удаляет,
// в том числе существующую БД со «старым» фиксированным именем.
func TestRestoreTestCreateFailsNoDrop(t *testing.T) {
	e := newRestoreEnv(t)
	write(t, filepath.Join(e.state, "db_goanime_restore_test"), "")
	code, out := e.run(t, "FAKE_CREATE_FAIL=1")
	calls, _ := os.ReadFile(filepath.Join(e.state, "calls.log"))
	if code == 0 || strings.Contains(string(calls), "DROP DATABASE") {
		t.Fatalf("код %d, DROP после неудачного CREATE:\n%s\n%s", code, out, calls)
	}
	if _, err := os.Stat(filepath.Join(e.state, "db_goanime_restore_test")); err != nil {
		t.Fatal("удалена чужая БД goanime_restore_test")
	}
}

// Два параллельных запуска: разные имена, оба успешны, после — ни одной временной БД.
func TestRestoreTestParallel(t *testing.T) {
	e := newRestoreEnv(t)
	var wg sync.WaitGroup
	res := make([]string, 2)
	for i := range res {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			code, out := e.run(t)
			res[i] = fmt.Sprintf("%d\n%s", code, out)
		}(i)
	}
	wg.Wait()
	for _, r := range res {
		if !strings.HasPrefix(r, "0\n") {
			t.Fatalf("параллельный запуск упал:\n%s", r)
		}
	}
	if n := e.createdNames(t); len(n) != 2 || n[0] == n[1] {
		t.Fatalf("имена не уникальны: %v", n)
	}
	if e.tempDBExists() {
		t.Fatal("временная БД осталась")
	}
}

// Статически: нет фиксированного имени, DROP только под флагом CREATED, нет DROP перед CREATE.
func TestRestoreTestNameAndDropGuard(t *testing.T) {
	b, err := os.ReadFile("../../scripts/restore-test.sh")
	if err != nil {
		t.Fatal(err)
	}
	s := string(b)
	if regexp.MustCompile(`(?m)^T=goanime_restore_test\s*$`).MatchString(s) {
		t.Error("фиксированное имя временной БД")
	}
	for _, want := range []string{`date -u +%Y%m%dt%H%M%Sz`, `$$`, `/dev/urandom`, `CREATED=0`, `if [ "$CREATED" = 1 ]; then`} {
		if !strings.Contains(s, want) {
			t.Errorf("нет %q", want)
		}
	}
	create := strings.Index(s, `-c "CREATE DATABASE $T"`)
	flag := strings.Index(s, "\nCREATED=1\n")
	if create < 0 || flag < create {
		t.Error("CREATED=1 должен идти сразу после CREATE")
	}
	if regexp.MustCompile(`DROP DATABASE[^\n]*-c "CREATE DATABASE`).MatchString(s) {
		t.Error("DROP перед CREATE")
	}
	guard := strings.Index(s, `if [ "$CREATED" = 1 ]; then`)
	drop := strings.Index(s, "DROP DATABASE")
	if drop < guard || strings.Count(s, "DROP DATABASE") != 1 {
		t.Error("DROP должен быть один и только под проверкой CREATED")
	}
}

// TestRestoreTestPosters — архив постеров рядом с дампом: все poster_key копии есть — OK;
// недостающий файл, повреждённый архив или его отсутствие при ключах в БД — ошибка.
func TestRestoreTestPosters(t *testing.T) {
	e := newRestoreEnv(t)
	k1, k2 := strings.Repeat("a", 32), strings.Repeat("b", 32)
	pd := filepath.Join(e.dir, "p")
	write(t, filepath.Join(pd, k1+".webp"), "x")
	mk := func() {
		out, err := exec.Command("bash", "-c", "cd "+e.dir+" && tar -czf x.posters.tar.gz -C p . && sha256sum x.posters.tar.gz > x.posters.tar.gz.sha256").CombinedOutput()
		if err != nil {
			t.Fatal(string(out))
		}
	}
	if code, out := e.run(t, "FAKE_POSTER_KEYS="+k1); code != 1 || !strings.Contains(out, "копия неполная") {
		t.Fatalf("без архива: %d\n%s", code, out)
	}
	mk()
	if code, out := e.run(t, "FAKE_POSTER_KEYS="+k1); code != 0 || !strings.Contains(out, "постеры: в БД 1, файлов в архиве 1 OK") {
		t.Fatalf("архив: %d\n%s", code, out)
	}
	if code, out := e.run(t, "FAKE_POSTER_KEYS="+k1+" "+k2); code != 1 || !strings.Contains(out, "постер "+k2+" нет в архиве") {
		t.Fatalf("нет файла: %d\n%s", code, out)
	}
	if err := os.WriteFile(filepath.Join(e.dir, "x.posters.tar.gz"), []byte("broken"), 0o644); err != nil {
		t.Fatal(err)
	}
	if code, out := e.run(t, "FAKE_POSTER_KEYS="+k1); code != 1 {
		t.Fatalf("повреждён: %d\n%s", code, out)
	}
}

// TestRestoreTestMedia — архив видео рядом с дампом (ADR 0011/0012): распаковка в новый каталог, сверка
// sha256 с описью, исходник для каждого storage_key и полный HLS (master → плейлисты → init/сегменты) для hls_key.
func TestRestoreTestMedia(t *testing.T) {
	const src, hk = "0123456789abcdef0123456789abcdef", "fedcba9876543210fedcba9876543210"
	keys := "s " + src + ";h " + hk
	build := func(t *testing.T, e restoreEnv, skipSeg bool) {
		t.Helper()
		m := filepath.Join(e.dir, "m")
		write(t, filepath.Join(m, "sources", src), "video")
		write(t, filepath.Join(m, "hls", hk, "master.m3u8"), "#EXTM3U\n#EXT-X-STREAM-INF:BANDWIDTH=1\n480p/index.m3u8\n")
		write(t, filepath.Join(m, "hls", hk, "480p/index.m3u8"), "#EXTM3U\n#EXT-X-MAP:URI=\"init_0.mp4\"\n#EXTINF:6.0,\nseg_00000.m4s\n#EXT-X-ENDLIST\n")
		write(t, filepath.Join(m, "hls", hk, "480p/init_0.mp4"), "init")
		if !skipSeg {
			write(t, filepath.Join(m, "hls", hk, "480p/seg_00000.m4s"), "seg")
		}
		out, err := exec.Command("bash", "-c", "cd "+m+" && find hls sources -type f | sort | xargs sha256sum > ../x.media.sha256sums && tar -cf ../x.media.tar hls sources && cd .. && sha256sum x.media.tar x.media.sha256sums > x.media.tar.sha256").CombinedOutput()
		if err != nil {
			t.Fatal(string(out))
		}
	}
	t.Run("полный архив", func(t *testing.T) {
		e := newRestoreEnv(t)
		build(t, e, false)
		code, out := e.run(t, "FAKE_MEDIA_KEYS="+keys)
		if code != 0 || !strings.Contains(out, "контрольные суммы OK") || !strings.Contains(out, "исходников 1, HLS 1 OK") {
			t.Fatalf("%d\n%s", code, out)
		}
	})
	t.Run("нет сегмента", func(t *testing.T) {
		e := newRestoreEnv(t)
		build(t, e, true)
		if code, out := e.run(t, "FAKE_MEDIA_KEYS="+keys); code == 0 || !strings.Contains(out, "нет 480p/seg_00000.m4s") {
			t.Fatalf("%d\n%s", code, out)
		}
	})
	t.Run("файл изменён после описи", func(t *testing.T) {
		e := newRestoreEnv(t)
		build(t, e, false)
		out, err := exec.Command("bash", "-c", "cd "+e.dir+" && sed 's/^[0-9a-f]*/0000000000000000000000000000000000000000000000000000000000000000/' x.media.sha256sums > x.media.sha256sums.new && mv x.media.sha256sums.new x.media.sha256sums && sha256sum x.media.tar x.media.sha256sums > x.media.tar.sha256").CombinedOutput()
		if err != nil {
			t.Fatal(string(out))
		}
		if code, out := e.run(t, "FAKE_MEDIA_KEYS="+keys); code == 0 || !strings.Contains(out, "контрольные суммы различаются") {
			t.Fatalf("%d\n%s", code, out)
		}
	})
	t.Run("нет исходника в архиве", func(t *testing.T) {
		e := newRestoreEnv(t)
		build(t, e, false)
		if code, out := e.run(t, "FAKE_MEDIA_KEYS="+keys+";s 11111111111111111111111111111111"); code == 0 || !strings.Contains(out, "исходник 11111111111111111111111111111111 нет") {
			t.Fatalf("%d\n%s", code, out)
		}
	})
	t.Run("архива нет, а ссылки есть", func(t *testing.T) {
		e := newRestoreEnv(t)
		if code, out := e.run(t, "FAKE_MEDIA_KEYS="+keys); code == 0 || !strings.Contains(out, "копия неполная") {
			t.Fatalf("%d\n%s", code, out)
		}
	})
}
