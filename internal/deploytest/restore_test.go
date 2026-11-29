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
  *avatar_pending_key*) printf '%s\n' ${FAKE_AVATAR_PENDING_KEYS:-};;
  *avatar_key*) printf '%s\n' ${FAKE_AVATAR_KEYS:-};;
  *poster_key*) printf '%s\n' ${FAKE_POSTER_KEYS:-};;
  *anime_frames*) printf '%s\n' ${FAKE_FRAME_KEYS:-};;
  *media_sources*) printf '%s\n' "${FAKE_MEDIA_KEYS:-}" | tr ';' '\n';;
  *restore_test_append_only*)
    if [ -n "${FAKE_APPEND_TABLES:-}" ]; then
      for t in $FAKE_APPEND_TABLES; do printf '%s\tid\tat\n' "$t"; done
    fi;;
  *restore_test_copy_max*) echo "${FAKE_COPY_MAX_ID:-0}";;
  *restore_test_live_max_before*) echo "${FAKE_LIVE_MAX_BEFORE:-0}";;
  *pg_tables*) if [ "${db#goanime_restore_test}" != "$db" ]; then printf '%s\n' ${FAKE_RESTORED_TABLES:-$FAKE_TABLES}; else printf '%s\n' $FAKE_TABLES; fi;;
  *md5*)
    if [ "${db#goanime_restore_test}" != "$db" ]; then
      if [ -n "${FAKE_SIG_COPY:-}" ]; then echo "$FAKE_SIG_COPY"
      elif [ -n "${FAKE_SIG_DIFF:-}" ]; then echo "5 bbb"
      else echo "5 aaa"
      fi
    else
      if [ -n "${FAKE_SIG_LIVE:-}" ]; then echo "$FAKE_SIG_LIVE"
      else echo "5 aaa"
      fi
    fi;;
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
	return e.runDump(t, filepath.Join(e.dir, "x.dump"), env...)
}

func (e restoreEnv) runDump(t *testing.T, dump string, env ...string) (int, string) {
	t.Helper()
	cmd := exec.Command("bash", "../../scripts/restore-test.sh", dump)
	cmd.Env = append(os.Environ(), append([]string{"PATH=" + filepath.Join(e.dir, "bin") + ":" + os.Getenv("PATH"),
		"STATE=" + e.state, "POSTGRES_USER=u", "POSTGRES_DB=goanime", "RESTORE_SMOKE=0",
		"FAKE_TABLES=anime anime_genres anime_relations episodes goose_db_version"}, env...)...)
	out, _ := cmd.CombinedOutput()
	return cmd.ProcessState.ExitCode(), string(out)
}

// namedDump копирует x.dump под именем goanime-YYYYMMDDTHHMMSSZ.dump (метка UTC, как у backup.sh).
func (e restoreEnv) namedDump(t *testing.T, stamp string) string {
	t.Helper()
	name := fmt.Sprintf("goanime-%s.dump", stamp)
	dst := filepath.Join(e.dir, name)
	b, err := os.ReadFile(filepath.Join(e.dir, "x.dump"))
	if err != nil {
		t.Fatal(err)
	}
	write(t, dst, string(b))
	out, err := exec.Command("bash", "-c", "cd "+e.dir+" && sha256sum "+name+" > "+name+".sha256").CombinedOutput()
	if err != nil {
		t.Fatal(string(out))
	}
	return dst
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
	if !strings.Contains(s, "append_only") || !strings.Contains(s, "restore_test_live_max_before") {
		t.Error("нет автоопределения журналов *_append_only или среза до метки дампа")
	}
}

// Сверка журнала «только дополняется»: рост источника после метки дампа не ошибка;
// отсутствие в копии строк, которые в источнике старше дампа, и порча префикса — ошибка.
// Без метки в имени файла — полная сверка (как раньше).
func TestRestoreTestAppendOnlyCutoff(t *testing.T) {
	common := []string{
		"FAKE_TABLES=admin_audit_log anime goose_db_version",
		"FAKE_APPEND_TABLES=admin_audit_log",
		"FAKE_SIG_LIVE=284 aaa",
		"FAKE_SIG_COPY=284 aaa",
	}
	stamp := "20261128T182128Z"
	for _, c := range []struct {
		name string
		env  []string
		dump string // empty = x.dump (нет метки UTC)
		code int
		want string
		deny string
	}{
		{
			name: "рост журнала после дампа — OK",
			env:  append(append([]string{}, common...), "FAKE_COPY_MAX_ID=284", "FAKE_LIVE_MAX_BEFORE=284"),
			dump: stamp,
			code: 0,
			want: "OK (срез id<=284, до 2026-11-28 18:21:28+00)",
			deny: "РАЗЛИЧИЕ",
		},
		{
			name: "в копии нет хвоста, который был до дампа",
			env:  append(append([]string{}, common...), "FAKE_COPY_MAX_ID=282", "FAKE_LIVE_MAX_BEFORE=284", "FAKE_SIG_LIVE=282 aaa", "FAKE_SIG_COPY=282 aaa"),
			dump: stamp,
			code: 1,
			want: "РАЗЛИЧИЕ (в источнике id 284 с меткой раньше дампа, в копии max 282)",
		},
		{
			name: "префикс до max id копии повреждён",
			env:  append(append([]string{}, common...), "FAKE_COPY_MAX_ID=284", "FAKE_LIVE_MAX_BEFORE=284", "FAKE_SIG_LIVE=284 aaa", "FAKE_SIG_COPY=283 bbb"),
			dump: stamp,
			code: 1,
			want: "РАЗЛИЧИЕ",
		},
		{
			name: "без метки в имени — полная сверка, расхождение ошибка",
			env:  []string{"FAKE_TABLES=admin_audit_log anime goose_db_version", "FAKE_APPEND_TABLES=admin_audit_log", "FAKE_SIG_DIFF=1"},
			code: 1,
			want: "РАЗЛИЧИЕ",
		},
	} {
		t.Run(c.name, func(t *testing.T) {
			e := newRestoreEnv(t)
			dump := filepath.Join(e.dir, "x.dump")
			if c.dump != "" {
				dump = e.namedDump(t, c.dump)
			}
			code, out := e.runDump(t, dump, c.env...)
			if code != c.code || !strings.Contains(out, c.want) {
				t.Fatalf("код %d, want %d, нет %q:\n%s", code, c.code, c.want, out)
			}
			if c.deny != "" && strings.Contains(out, c.deny) {
				t.Fatalf("не ожидалось %q:\n%s", c.deny, out)
			}
			if e.tempDBExists() {
				t.Fatalf("временная БД осталась:\n%s", out)
			}
			if !strings.Contains(out, "admin_audit_log") {
				t.Errorf("таблица admin_audit_log не сравнивалась:\n%s", out)
			}
		})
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

// leftoverRestoreStaging — подкаталоги/файлы текущего запуска в каталоге staging.
func leftoverRestoreStaging(t *testing.T, tmpdir string) []string {
	t.Helper()
	entries, err := os.ReadDir(tmpdir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		t.Fatal(err)
	}
	var left []string
	for _, e := range entries {
		name := e.Name()
		if strings.HasPrefix(name, "goanime-restore") || strings.HasPrefix(name, "goanime-web-restore") {
			left = append(left, name)
		}
	}
	return left
}

func assertRestoreTmpdir(t *testing.T, dir string, out string) {
	t.Helper()
	fi, err := os.Stat(dir)
	if err != nil {
		t.Fatalf(".tmp не создан: %v\n%s", err, out)
	}
	if !fi.IsDir() {
		t.Fatal(".tmp не каталог")
	}
	if fi.Mode().Perm() != 0o700 {
		t.Fatalf("права .tmp %v, нужны 0700", fi.Mode().Perm())
	}
	if left := leftoverRestoreStaging(t, dir); len(left) != 0 {
		t.Fatalf("после выхода остался staging: %v", left)
	}
}

// TestRestoreTestTmpdirOffTmp — регрессия: крупные временные пути не на /tmp.
func TestRestoreTestTmpdirOffTmp(t *testing.T) {
	src, err := os.ReadFile("../../scripts/restore-test.sh")
	if err != nil {
		t.Fatal(err)
	}
	s := string(src)
	if regexp.MustCompile(`mktemp(\s+-[^\n]+)?\s+/tmp/`).Match(src) {
		t.Fatal("scripts/restore-test.sh снова вызывает mktemp под /tmp")
	}
	if strings.Contains(s, `>"/tmp/goanime-restore-`) || strings.Contains(s, `/tmp/goanime-restore-media-`) {
		t.Fatal("scripts/restore-test.sh снова пишет крупные временные файлы в /tmp")
	}
	for _, want := range []string{"RESTORE_TMPDIR", "BACKUP_TMPDIR", `backups/.tmp`, "chmod 700"} {
		if !strings.Contains(s, want) {
			t.Errorf("нет %q", want)
		}
	}
}

// TestRestoreTestTmpdirExistingBackup — с аргументом-дампом staging по умолчанию
// <каталог дампа>/.tmp (0700); распаковка media не в /tmp; после успеха подкаталоги
// запуска удалены, sentinel в .tmp на месте (ротация/уборка .tmp не трогают).
func TestRestoreTestTmpdirExistingBackup(t *testing.T) {
	e := newRestoreEnv(t)
	const src, hk = "0123456789abcdef0123456789abcdef", "fedcba9876543210fedcba9876543210"
	m := filepath.Join(e.dir, "m")
	write(t, filepath.Join(m, "sources", src), "video")
	write(t, filepath.Join(m, "hls", hk, "master.m3u8"), "#EXTM3U\n#EXT-X-STREAM-INF:BANDWIDTH=1\n480p/index.m3u8\n")
	write(t, filepath.Join(m, "hls", hk, "480p/index.m3u8"), "#EXTM3U\n#EXT-X-MAP:URI=\"init_0.mp4\"\n#EXTINF:6.0,\nseg_00000.m4s\n#EXT-X-ENDLIST\n")
	write(t, filepath.Join(m, "hls", hk, "480p/init_0.mp4"), "init")
	write(t, filepath.Join(m, "hls", hk, "480p/seg_00000.m4s"), "seg")
	out, err := exec.Command("bash", "-c", "cd "+m+" && find hls sources -type f | sort | xargs sha256sum > ../x.media.sha256sums && tar -cf ../x.media.tar hls sources && cd .. && sha256sum x.media.tar x.media.sha256sums > x.media.tar.sha256").CombinedOutput()
	if err != nil {
		t.Fatal(string(out))
	}
	tmpdir := filepath.Join(e.dir, ".tmp")
	sentinel := filepath.Join(tmpdir, "sentinel")
	write(t, sentinel, "must-keep")
	code, stdout := e.run(t, "FAKE_MEDIA_KEYS=s "+src+";h "+hk)
	if code != 0 || !strings.Contains(stdout, "контрольные суммы OK") {
		t.Fatalf("%d\n%s", code, stdout)
	}
	assertRestoreTmpdir(t, tmpdir, stdout)
	if _, err := os.Stat(sentinel); err != nil {
		t.Fatalf("уборка удалила sentinel в .tmp: %v", err)
	}
}

// TestRestoreTestTmpdirCleanupOnFail — при сбое после распаковки media staging
// удаляется, .tmp и чужие файлы в нём остаются.
func TestRestoreTestTmpdirCleanupOnFail(t *testing.T) {
	e := newRestoreEnv(t)
	const src = "0123456789abcdef0123456789abcdef"
	m := filepath.Join(e.dir, "m")
	write(t, filepath.Join(m, "sources", src), "video")
	out, err := exec.Command("bash", "-c", "cd "+m+" && find sources -type f | sort | xargs sha256sum > ../x.media.sha256sums && tar -cf ../x.media.tar sources && cd .. && sha256sum x.media.tar x.media.sha256sums > x.media.tar.sha256").CombinedOutput()
	if err != nil {
		t.Fatal(string(out))
	}
	// Опись не совпадёт с файлом — сбой после создания MEDIA_TMP.
	out, err = exec.Command("bash", "-c", "cd "+e.dir+" && sed 's/^[0-9a-f]*/0000000000000000000000000000000000000000000000000000000000000000/' x.media.sha256sums > x.media.sha256sums.new && mv x.media.sha256sums.new x.media.sha256sums && sha256sum x.media.tar x.media.sha256sums > x.media.tar.sha256").CombinedOutput()
	if err != nil {
		t.Fatal(string(out))
	}
	tmpdir := filepath.Join(e.dir, ".tmp")
	sentinel := filepath.Join(tmpdir, "sentinel")
	write(t, sentinel, "must-keep")
	code, stdout := e.run(t, "FAKE_MEDIA_KEYS=s "+src)
	if code == 0 || !strings.Contains(stdout, "контрольные суммы различаются") {
		t.Fatalf("ожидали провал сверки: %d\n%s", code, stdout)
	}
	assertRestoreTmpdir(t, tmpdir, stdout)
	if _, err := os.Stat(sentinel); err != nil {
		t.Fatalf("уборка при сбое удалила sentinel в .tmp: %v", err)
	}
	if e.tempDBExists() {
		t.Fatal("временная БД осталась")
	}
}

// TestRestoreTestTmpdirEnv — RESTORE_TMPDIR важнее каталога дампа; BACKUP_TMPDIR
// используется, если RESTORE_TMPDIR не задан.
func TestRestoreTestTmpdirEnv(t *testing.T) {
	t.Run("RESTORE_TMPDIR", func(t *testing.T) {
		e := newRestoreEnv(t)
		stage := filepath.Join(e.dir, "custom-restore")
		code, out := e.run(t, "RESTORE_TMPDIR="+stage, "BACKUP_TMPDIR="+filepath.Join(e.dir, "ignored-backup"))
		if code != 0 {
			t.Fatalf("%d\n%s", code, out)
		}
		assertRestoreTmpdir(t, stage, out)
		if _, err := os.Stat(filepath.Join(e.dir, ".tmp")); !os.IsNotExist(err) {
			t.Fatalf("при RESTORE_TMPDIR не должны писать в <дамп>/.tmp: %v", err)
		}
		if _, err := os.Stat(filepath.Join(e.dir, "ignored-backup")); !os.IsNotExist(err) {
			t.Fatalf("RESTORE_TMPDIR должен быть важнее BACKUP_TMPDIR: %v", err)
		}
	})
	t.Run("BACKUP_TMPDIR", func(t *testing.T) {
		e := newRestoreEnv(t)
		stage := filepath.Join(e.dir, "custom-backup")
		code, out := e.run(t, "BACKUP_TMPDIR="+stage)
		if code != 0 {
			t.Fatalf("%d\n%s", code, out)
		}
		assertRestoreTmpdir(t, stage, out)
		if _, err := os.Stat(filepath.Join(e.dir, ".tmp")); !os.IsNotExist(err) {
			t.Fatalf("при BACKUP_TMPDIR не должны писать в <дамп>/.tmp: %v", err)
		}
	})
}

// TestRestoreTestFrames — архив кадров рядом с дампом (ADR 0073): для каждого key
// есть <key>.webp и <key>-thumb.webp; повреждённый архив или его отсутствие при
// ключах в БД — ошибка.
func TestRestoreTestFrames(t *testing.T) {
	k1, k2 := strings.Repeat("c", 32), strings.Repeat("d", 32)
	mk := func(t *testing.T, e restoreEnv, keys ...string) {
		t.Helper()
		fd := filepath.Join(e.dir, "f")
		for _, k := range keys {
			write(t, filepath.Join(fd, k+".webp"), "frame")
			write(t, filepath.Join(fd, k+"-thumb.webp"), "thumb")
		}
		out, err := exec.Command("bash", "-c", "cd "+e.dir+" && tar -czf x.frames.tar.gz -C f . && sha256sum x.frames.tar.gz > x.frames.tar.gz.sha256").CombinedOutput()
		if err != nil {
			t.Fatal(string(out))
		}
	}
	t.Run("архива нет, а ключи есть", func(t *testing.T) {
		e := newRestoreEnv(t)
		if code, out := e.run(t, "FAKE_FRAME_KEYS="+k1); code != 1 || !strings.Contains(out, "копия неполная") {
			t.Fatalf("без архива: %d\n%s", code, out)
		}
	})
	t.Run("полный архив", func(t *testing.T) {
		e := newRestoreEnv(t)
		mk(t, e, k1)
		if code, out := e.run(t, "FAKE_FRAME_KEYS="+k1); code != 0 || !strings.Contains(out, "кадры: в БД 1, файлов в архиве 2 OK") {
			t.Fatalf("архив: %d\n%s", code, out)
		}
	})
	t.Run("нет превью", func(t *testing.T) {
		e := newRestoreEnv(t)
		fd := filepath.Join(e.dir, "f")
		write(t, filepath.Join(fd, k1+".webp"), "frame")
		out, err := exec.Command("bash", "-c", "cd "+e.dir+" && tar -czf x.frames.tar.gz -C f . && sha256sum x.frames.tar.gz > x.frames.tar.gz.sha256").CombinedOutput()
		if err != nil {
			t.Fatal(string(out))
		}
		if code, stdout := e.run(t, "FAKE_FRAME_KEYS="+k1); code != 1 || !strings.Contains(stdout, "кадр "+k1+"-thumb нет в архиве") {
			t.Fatalf("нет превью: %d\n%s", code, stdout)
		}
	})
	t.Run("нет файла", func(t *testing.T) {
		e := newRestoreEnv(t)
		mk(t, e, k1)
		if code, out := e.run(t, "FAKE_FRAME_KEYS="+k1+" "+k2); code != 1 || !strings.Contains(out, "кадр "+k2+" нет в архиве") {
			t.Fatalf("нет файла: %d\n%s", code, out)
		}
	})
	t.Run("повреждённый архив", func(t *testing.T) {
		e := newRestoreEnv(t)
		mk(t, e, k1)
		if err := os.WriteFile(filepath.Join(e.dir, "x.frames.tar.gz"), []byte("broken"), 0o644); err != nil {
			t.Fatal(err)
		}
		if code, out := e.run(t, "FAKE_FRAME_KEYS="+k1); code != 1 {
			t.Fatalf("повреждён: %d\n%s", code, out)
		}
	})
}

// TestRestoreTestChecksPendingAvatars — аватары на проверке (ADR 0076) лежат в pending/<key>.webp внутри
// avatars.tar.gz: restore-test сверяет и одобренные файлы в корне архива, и заявки в pending/.
func TestRestoreTestChecksPendingAvatars(t *testing.T) {
	ok, pend, miss := strings.Repeat("e", 32), strings.Repeat("f", 32), strings.Repeat("9", 32)
	mk := func(t *testing.T, e restoreEnv, files ...string) {
		t.Helper()
		ad := filepath.Join(e.dir, "a")
		for _, f := range files {
			write(t, filepath.Join(ad, f), "img")
		}
		out, err := exec.Command("bash", "-c", "cd "+e.dir+" && tar -czf x.avatars.tar.gz -C a . && sha256sum x.avatars.tar.gz > x.avatars.tar.gz.sha256").CombinedOutput()
		if err != nil {
			t.Fatal(string(out))
		}
	}
	t.Run("архива нет, а заявка есть", func(t *testing.T) {
		e := newRestoreEnv(t)
		if code, out := e.run(t, "FAKE_AVATAR_PENDING_KEYS="+pend); code != 1 || !strings.Contains(out, "на проверке 1") || !strings.Contains(out, "копия неполная") {
			t.Fatalf("без архива: %d\n%s", code, out)
		}
	})
	t.Run("одобренный и заявка на месте", func(t *testing.T) {
		e := newRestoreEnv(t)
		mk(t, e, ok+".webp", "pending/"+pend+".webp")
		if code, out := e.run(t, "FAKE_AVATAR_KEYS="+ok, "FAKE_AVATAR_PENDING_KEYS="+pend); code != 0 || !strings.Contains(out, "аватары: в БД 1, на проверке 1, файлов в архиве 2 OK") {
			t.Fatalf("архив: %d\n%s", code, out)
		}
	})
	t.Run("заявка лежит не в pending/", func(t *testing.T) {
		e := newRestoreEnv(t)
		mk(t, e, pend+".webp")
		if code, out := e.run(t, "FAKE_AVATAR_PENDING_KEYS="+pend); code != 1 || !strings.Contains(out, "аватар на проверке "+pend+" нет в архиве") {
			t.Fatalf("не в pending/: %d\n%s", code, out)
		}
	})
	t.Run("нет файла заявки", func(t *testing.T) {
		e := newRestoreEnv(t)
		mk(t, e, ok+".webp", "pending/"+pend+".webp")
		if code, out := e.run(t, "FAKE_AVATAR_KEYS="+ok, "FAKE_AVATAR_PENDING_KEYS="+pend+" "+miss); code != 1 || !strings.Contains(out, "аватар на проверке "+miss+" нет в архиве") {
			t.Fatalf("нет файла: %d\n%s", code, out)
		}
	})
	t.Run("копия до миграции 00043: заявок нет", func(t *testing.T) {
		e := newRestoreEnv(t)
		mk(t, e, ok+".webp")
		if code, out := e.run(t, "FAKE_AVATAR_KEYS="+ok); code != 0 || !strings.Contains(out, "аватары: в БД 1, на проверке 0") {
			t.Fatalf("без заявок: %d\n%s", code, out)
		}
	})
}

// smokeLaunchAssigns reports whether the restore-test smoke command sets name to an empty value.
func smokeLaunchAssigns(src, name string) bool {
	return regexp.MustCompile(`(?m)^[ \t]*APP_ENV=dev APP_ADDR=.*` + regexp.QuoteMeta(name) + `=''`).MatchString(src)
}

// TestRestoreTestSmokeOverridesMetricsAddr — регрессия: smoke запускает bin/web
// с пустым APP_METRICS_ADDR, чтобы не занять 127.0.0.1:9101 живого сервиса.
func TestRestoreTestSmokeOverridesMetricsAddr(t *testing.T) {
	src, err := os.ReadFile("../../scripts/restore-test.sh")
	if err != nil {
		t.Fatal(err)
	}
	s := string(src)
	if !smokeLaunchAssigns(s, "APP_METRICS_ADDR") {
		t.Fatal("smoke-запуск bin/web должен задавать пустой APP_METRICS_ADDR вместе с APP_ADDR")
	}
}

// TestRestoreTestSmokeClearsMailEnv — регрессия: smoke обнуляет APP_MAIL и APP_SMTP_*,
// чтобы не унаследовать с живого .env пользователя SMTP без пароля из unit-файла.
func TestRestoreTestSmokeClearsMailEnv(t *testing.T) {
	src, err := os.ReadFile("../../scripts/restore-test.sh")
	if err != nil {
		t.Fatal(err)
	}
	s := string(src)
	for _, name := range []string{"APP_MAIL", "APP_MAIL_FROM", "APP_MAIL_OUTBOX", "APP_SMTP_ADDR", "APP_SMTP_USER", "APP_SMTP_PASSWORD"} {
		if !smokeLaunchAssigns(s, name) {
			t.Fatalf("smoke-запуск bin/web должен задавать пустой %s", name)
		}
	}
	if !regexp.MustCompile(`(?m)^[ \t]*APP_ENV=dev APP_ADDR=.*APP_METRICS_ADDR=''.*APP_MAIL=''.*APP_SMTP_USER=''.*APP_SMTP_PASSWORD=''.* "\$WEB"`).MatchString(s) {
		t.Fatal("пустые переменные почты должны стоять в той же команде запуска, что и APP_ADDR")
	}
}

const fakeSmokeWeb = `#!/usr/bin/env bash
set -euo pipefail
{
  printf 'APP_METRICS_ADDR=%s\n' "${APP_METRICS_ADDR-unset}"
  printf 'APP_ADDR=%s\n' "${APP_ADDR-}"
  printf 'APP_MAIL=%s\n' "${APP_MAIL-unset}"
  printf 'APP_MAIL_FROM=%s\n' "${APP_MAIL_FROM-unset}"
  printf 'APP_MAIL_OUTBOX=%s\n' "${APP_MAIL_OUTBOX-unset}"
  printf 'APP_SMTP_ADDR=%s\n' "${APP_SMTP_ADDR-unset}"
  printf 'APP_SMTP_USER=%s\n' "${APP_SMTP_USER-unset}"
  printf 'APP_SMTP_PASSWORD=%s\n' "${APP_SMTP_PASSWORD-unset}"
} > "${STATE:?}/web.env"
exec python3 -c '
import os
from http.server import BaseHTTPRequestHandler, HTTPServer
from urllib.parse import parse_qs
addr = os.environ.get("APP_ADDR", "127.0.0.1:18081")
host, port = addr.rsplit(":", 1)
class H(BaseHTTPRequestHandler):
    def do_GET(self):
        path = self.path.split("?", 1)[0]
        if path in ("/livez", "/readyz"):
            body = b"ok"
            self.send_response(200)
        elif path == "/age":
            body = b"""<form method="post"><input type="hidden" name="_csrf" value="tok"></form>"""
            self.send_response(200)
        elif path == "/catalog":
            cookie = self.headers.get("Cookie") or ""
            if "age_ok=v2." not in cookie:
                self.send_response(303)
                self.send_header("Location", "/age")
                self.send_header("Content-Length", "0")
                self.end_headers()
                return
            body = "Найдено: 1".encode()
            self.send_response(200)
        else:
            body = b""
            self.send_response(404)
        self.send_header("Content-Length", str(len(body)))
        self.end_headers()
        self.wfile.write(body)
    def do_POST(self):
        path = self.path.split("?", 1)[0]
        n = int(self.headers.get("Content-Length") or 0)
        form = parse_qs(self.rfile.read(n).decode())
        if path == "/age" and form.get("confirm", [""])[0] == "yes" and form.get("_csrf", [""])[0] == "tok":
            self.send_response(303)
            self.send_header("Set-Cookie", "age_ok=v2.1.2.test; Path=/")
            self.send_header("Location", "/")
            self.send_header("Content-Length", "0")
            self.end_headers()
            return
        self.send_response(403)
        self.send_header("Content-Length", "0")
        self.end_headers()
    def log_message(self, *args):
        pass
HTTPServer((host, int(port)), H).serve_forever()
'
`

const fakeSmokeGo = `#!/usr/bin/env bash
set -euo pipefail
out=""
while [ $# -gt 0 ]; do
  case "$1" in
    -o) out=$2; shift 2 ;;
    *) shift ;;
  esac
done
[ -n "$out" ]
cp "${FAKE_WEB_SRC:?}" "$out"
chmod +x "$out"
`

func writeFakeSmokeWeb(t *testing.T, e restoreEnv) {
	t.Helper()
	write(t, filepath.Join(e.dir, "bin/go"), fakeSmokeGo)
	write(t, filepath.Join(e.dir, "fakeweb.sh"), fakeSmokeWeb)
}

func runRestoreSmoke(t *testing.T, e restoreEnv, extraEnv ...string) (int, string) {
	t.Helper()
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("нет python3")
	}
	if _, err := exec.LookPath("curl"); err != nil {
		t.Skip("нет curl")
	}
	cmd := exec.Command("bash", "../../scripts/restore-test.sh", filepath.Join(e.dir, "x.dump"))
	cmd.Env = append([]string{
		"PATH=" + filepath.Join(e.dir, "bin") + string(os.PathListSeparator) + os.Getenv("PATH"),
		"STATE=" + e.state,
		"FAKE_WEB_SRC=" + filepath.Join(e.dir, "fakeweb.sh"),
		"POSTGRES_USER=u",
		"POSTGRES_PASSWORD=x",
		"POSTGRES_DB=goanime",
		"POSTGRES_PORT=5433",
		"RESTORE_SMOKE=1",
		"FAKE_TABLES=anime",
		"HOME=" + e.dir,
	}, extraEnv...)
	out, _ := cmd.CombinedOutput()
	return cmd.ProcessState.ExitCode(), string(out)
}

func requireEmptySmokeEnv(t *testing.T, env, name, out string) {
	t.Helper()
	if !strings.Contains(env, name+"=\n") && !strings.Contains(env, name+"=\r\n") {
		t.Fatalf("smoke не обнулил %s: %q\n%s", name, env, out)
	}
}

// TestRestoreTestSmokeDoesNotInheritMetricsAddr — при APP_METRICS_ADDR=127.0.0.1:9101
// в окружении (как на srv177 из .env) smoke-процесс получает пустое значение и стартует.
func TestRestoreTestSmokeDoesNotInheritMetricsAddr(t *testing.T) {
	e := newRestoreEnv(t)
	writeFakeSmokeWeb(t, e)
	code, out := runRestoreSmoke(t, e, "APP_METRICS_ADDR=127.0.0.1:9101")
	if code != 0 {
		t.Fatalf("smoke: %d\n%s", code, out)
	}
	if !strings.Contains(out, "smoke: /readyz 200") {
		t.Fatalf("нет успешного smoke:\n%s", out)
	}
	got, err := os.ReadFile(filepath.Join(e.state, "web.env"))
	if err != nil {
		t.Fatalf("smoke не записал окружение: %v\n%s", err, out)
	}
	env := string(got)
	requireEmptySmokeEnv(t, env, "APP_METRICS_ADDR", out)
	if strings.Contains(env, "127.0.0.1:9101") {
		t.Fatalf("APP_METRICS_ADDR не сброшен: %q", env)
	}
	if e.tempDBExists() {
		t.Fatal("временная БД осталась")
	}
}

// TestRestoreTestSmokeDoesNotInheritSMTPUser — как на srv177: APP_SMTP_USER (и APP_MAIL=smtp)
// есть в окружении, APP_SMTP_PASSWORD нет. Smoke должен стартовать с выключенной почтой
// и ответить /readyz 200, не унаследовав пользователя SMTP.
func TestRestoreTestSmokeDoesNotInheritSMTPUser(t *testing.T) {
	e := newRestoreEnv(t)
	writeFakeSmokeWeb(t, e)
	code, out := runRestoreSmoke(t, e,
		"APP_MAIL=smtp",
		"APP_MAIL_FROM=Hentaiplus <noreply@example.test>",
		"APP_SMTP_ADDR=smtp.example.test:465",
		"APP_SMTP_USER=u",
		// APP_SMTP_PASSWORD намеренно не задан
	)
	if code != 0 {
		t.Fatalf("smoke: %d\n%s", code, out)
	}
	if !strings.Contains(out, "smoke: /readyz 200") {
		t.Fatalf("нет успешного smoke:\n%s", out)
	}
	got, err := os.ReadFile(filepath.Join(e.state, "web.env"))
	if err != nil {
		t.Fatalf("smoke не записал окружение: %v\n%s", err, out)
	}
	env := string(got)
	for _, name := range []string{"APP_MAIL", "APP_MAIL_FROM", "APP_MAIL_OUTBOX", "APP_SMTP_ADDR", "APP_SMTP_USER", "APP_SMTP_PASSWORD"} {
		requireEmptySmokeEnv(t, env, name, out)
	}
	if strings.Contains(env, "smtp.example.test") || strings.Contains(env, "noreply@example.test") {
		t.Fatalf("параметры почты не сброшены: %q", env)
	}
	if strings.Contains(env, "APP_SMTP_USER=u") {
		t.Fatalf("APP_SMTP_USER унаследован: %q", env)
	}
	if e.tempDBExists() {
		t.Fatal("временная БД осталась")
	}
}
