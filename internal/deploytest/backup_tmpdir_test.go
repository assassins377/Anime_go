package deploytest

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"goanime/internal/metrics"
)

// backupScriptEnv — изолированное окружение для scripts/backup.sh: без серверного
// /etc/goanime/backup-offsite.env и с поддельным docker compose exec.
func backupScriptEnv(t *testing.T, root, backups, status string, extra ...string) []string {
	t.Helper()
	return append(append(os.Environ(), []string{
		"PATH=" + filepath.Join(root, "bin") + ":" + os.Getenv("PATH"),
		"POSTGRES_USER=u",
		"POSTGRES_DB=d",
		"BACKUP_STATUS_FILE=" + status,
		"APP_MEDIA_DIR=",
		"MEDIA_DIR=",
		"BACKUP_OFFSITE_ENV=" + filepath.Join(root, "no-such-offsite.env"),
		"BACKUP_S3_ENV=" + filepath.Join(root, "s3.env"),
		"BACKUP_AGE_RECIPIENT=" + filepath.Join(root, "age.pub"),
		"RCLONE_CONFIG=" + filepath.Join(root, "rclone.conf"),
	}...), extra...)
}

func runBackup(t *testing.T, root, backups string, env []string) (int, string) {
	t.Helper()
	cmd := exec.Command("bash", filepath.Join(root, "scripts/backup.sh"), backups)
	cmd.Env = env
	out, _ := cmd.CombinedOutput()
	return cmd.ProcessState.ExitCode(), string(out)
}

func setupBackupRoot(t *testing.T) (root, backups, status string) {
	t.Helper()
	root = t.TempDir()
	src, err := os.ReadFile("../../scripts/backup.sh")
	if err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(root, "scripts/backup.sh"), string(src))
	write(t, filepath.Join(root, "bin/docker"), "#!/usr/bin/env bash\necho DUMPDATA\n")
	backups = filepath.Join(root, "backups")
	status = filepath.Join(root, "state/backup.prom")
	return root, backups, status
}

func setupFakeOffsite(t *testing.T, root string) (logPath, remote string) {
	t.Helper()
	logPath = filepath.Join(root, "fake.log")
	remote = filepath.Join(root, "remote")
	if err := os.MkdirAll(remote, 0o755); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(root, "age.pub"), "test-recipient\n")
	// Фиктивные реквизиты только для проверки «не пусто»; в чат и логи теста не печатаем.
	write(t, filepath.Join(root, "s3.env"), "AWS_ACCESS_KEY_ID=testkey\nAWS_SECRET_ACCESS_KEY=testsecret\n")
	write(t, filepath.Join(root, "rclone.conf"), "[twc]\ntype = s3\n")
	write(t, filepath.Join(root, "bin/age"), `#!/usr/bin/env bash
set -euo pipefail
echo "age $*" >> "${BACKUP_FAKE_LOG:?}"
out=""; src=""
while [ $# -gt 0 ]; do
  case "$1" in
    -R) shift 2 ;;
    -o) out=$2; shift 2 ;;
    *) src=$1; shift ;;
  esac
done
[ -n "$out" ] && [ -n "$src" ]
echo "age-out=$out" >> "$BACKUP_FAKE_LOG"
cp "$src" "$out"
`)
	write(t, filepath.Join(root, "bin/rclone"), `#!/usr/bin/env bash
set -euo pipefail
echo "rclone $*" >> "${BACKUP_FAKE_LOG:?}"
cmd=$1; shift
args=()
while [ $# -gt 0 ]; do
  case "$1" in
    --config|--s3-acl|--retries|--low-level-retries|--include|--s3-upload-cutoff) shift 2 ;;
    --checksum|--dirs-only|--files-only) shift ;;
    --*) shift ;;
    *) args+=("$1"); shift ;;
  esac
done
to_local() {
  local p=$1
  if [[ "$p" == twc:* ]]; then
    p="${BACKUP_FAKE_REMOTE:?}/${p#twc:}"
  fi
  printf '%s' "$p"
}
case "$cmd" in
  copy)
    src=$(to_local "${args[0]}")
    dest=$(to_local "${args[1]}")
    echo "copy-src=$src" >> "$BACKUP_FAKE_LOG"
    echo "copy-dest=$dest" >> "$BACKUP_FAKE_LOG"
    if [ "${BACKUP_FAKE_FAIL_CHECK:-0}" = 1 ] && [[ "$dest" == *goanime-offsite-check-* ]]; then
      echo "fake rclone: сверка" >&2
      exit 1
    fi
    mkdir -p "$dest"
    if [ -d "$src" ]; then cp -a "$src"/. "$dest"/; else cp -a "$src" "$dest"; fi
    # Настоящий rclone копирует только --include '*.age' и ciphertext.sha256; манифест без шифрования не выгружается.
    if [[ "$dest" == */remote/* ]]; then rm -f "$dest/manifest.sha256"; fi
    if [ "${BACKUP_FAKE_CORRUPT:-0}" = 1 ] && [[ "$dest" == */remote/* ]]; then
      for f in "$dest"/*.dump.age; do [ -f "$f" ] && echo x >> "$f"; done
    fi
    ;;
  lsf)
    dir=$(to_local "${args[0]}")
    [ -d "$dir" ] || exit 0
    for d in "$dir"/*/; do [ -d "$d" ] && printf '%s/\n' "$(basename "$d")"; done
    exit 0
    ;;
  md5sum)
    dir=$(to_local "${args[0]}")
    [ -d "$dir" ] || exit 0
    ( cd "$dir" && md5sum -- * )
    ;;
  purge) exit 0 ;;
  *) echo "fake rclone: неизвестная команда $cmd" >&2; exit 1 ;;
esac
`)
	return logPath, remote
}

func assertPathsUnderTmpdir(t *testing.T, logPath, tmpdir string) {
	t.Helper()
	b, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatal(err)
	}
	re := regexp.MustCompile(`(?m)^(?:age-out|copy-src|copy-dest)=(.*)$`)
	found := 0
	for _, m := range re.FindAllStringSubmatch(string(b), -1) {
		p := m[1]
		if strings.Contains(p, "/remote/") {
			continue // выгрузка в поддельный «S3», не staging
		}
		found++
		if !strings.HasPrefix(p, tmpdir+string(os.PathSeparator)) && p != tmpdir {
			t.Errorf("временный путь вне %s: %s", tmpdir, p)
		}
		if strings.HasPrefix(p, "/tmp/goanime-offsite") {
			t.Errorf("staging на /tmp: %s", p)
		}
	}
	if found == 0 {
		t.Fatalf("в журнале подделок нет путей staging:\n%s", b)
	}
}

func leftoverStaging(t *testing.T, tmpdir string) []string {
	t.Helper()
	var left []string
	entries, err := os.ReadDir(tmpdir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		t.Fatal(err)
	}
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), "goanime-offsite") {
			left = append(left, e.Name())
		}
	}
	return left
}

// TestBackupTmpdirOffsite — шифрование и сверка идут в <каталог>/.tmp (0700),
// не в /tmp; после успеха staging удаляется, каталог .tmp остаётся.
func TestBackupTmpdirOffsite(t *testing.T) {
	root, backups, status := setupBackupRoot(t)
	logPath, remote := setupFakeOffsite(t, root)
	env := backupScriptEnv(t, root, backups, status,
		"BACKUP_OFFSITE=1",
		"BACKUP_OFFSITE_BUCKET=test-bucket",
		"BACKUP_FAKE_LOG="+logPath,
		"BACKUP_FAKE_REMOTE="+remote,
	)
	if code, out := runBackup(t, root, backups, env); code != 0 {
		t.Fatalf("бэкап+off-site: %d\n%s", code, out)
	}
	tmpdir := filepath.Join(backups, ".tmp")
	fi, err := os.Stat(tmpdir)
	if err != nil {
		t.Fatalf(".tmp не создан: %v", err)
	}
	if !fi.IsDir() {
		t.Fatal(".tmp не каталог")
	}
	if fi.Mode().Perm() != 0o700 {
		t.Fatalf("права .tmp %v, нужны 0700", fi.Mode().Perm())
	}
	if left := leftoverStaging(t, tmpdir); len(left) != 0 {
		t.Fatalf("после успеха остался staging: %v", left)
	}
	assertPathsUnderTmpdir(t, logPath, tmpdir)
	st := metrics.ReadBackupStatus(status, time.Now())
	if !st.OK || st.OffsiteSuccess <= 0 || st.OffsiteFailure != 0 || st.OffsiteSizeBytes <= 0 {
		t.Fatalf("метрики off-site: %+v", st)
	}
}

// TestBackupTmpdirCleanupOnFail — при провале сверки локальная копия остаётся,
// staging в .tmp удаляется, пишется провал off-site.
func TestBackupTmpdirCleanupOnFail(t *testing.T) {
	root, backups, status := setupBackupRoot(t)
	logPath, remote := setupFakeOffsite(t, root)
	env := backupScriptEnv(t, root, backups, status,
		"BACKUP_OFFSITE=1",
		"BACKUP_OFFSITE_BUCKET=test-bucket",
		"BACKUP_FAKE_LOG="+logPath,
		"BACKUP_FAKE_REMOTE="+remote,
		"BACKUP_FAKE_FAIL_CHECK=1",
	)
	code, out := runBackup(t, root, backups, env)
	if code == 0 || !strings.Contains(out, "выгрузка off-site ПРОВАЛЕНА") {
		t.Fatalf("ожидали провал off-site: %d\n%s", code, out)
	}
	dumps, _ := filepath.Glob(filepath.Join(backups, "goanime-*.dump"))
	if len(dumps) != 1 {
		t.Fatalf("локальная копия должна сохраниться: %v", dumps)
	}
	tmpdir := filepath.Join(backups, ".tmp")
	if fi, err := os.Stat(tmpdir); err != nil {
		t.Fatalf(".tmp должен остаться: %v", err)
	} else if fi.Mode().Perm() != 0o700 {
		t.Fatalf("права .tmp %v, нужны 0700", fi.Mode().Perm())
	}
	if left := leftoverStaging(t, tmpdir); len(left) != 0 {
		t.Fatalf("после провала остался staging: %v", left)
	}
	st := metrics.ReadBackupStatus(status, time.Now())
	if !st.OK || st.LastSuccess <= 0 || st.OffsiteFailure <= 0 || st.OffsiteSuccess != 0 {
		t.Fatalf("после провала off-site: %+v", st)
	}
}

// TestBackupRotationIgnoresTmp — ротация трогает только goanime-*.dump в корне
// каталога копий; содержимое .tmp и размер копии его не учитывают.
func TestBackupRotationIgnoresTmp(t *testing.T) {
	root, backups, status := setupBackupRoot(t)
	if err := os.MkdirAll(backups, 0o755); err != nil {
		t.Fatal(err)
	}
	old := []string{"goanime-20260101T000000Z.dump", "goanime-20260102T000000Z.dump", "goanime-20260103T000000Z.dump"}
	for i, name := range old {
		p := filepath.Join(backups, name)
		if err := os.WriteFile(p, []byte("old-"+name), 0o600); err != nil {
			t.Fatal(err)
		}
		ts := time.Now().Add(-time.Duration(len(old)-i) * time.Hour)
		if err := os.Chtimes(p, ts, ts); err != nil {
			t.Fatal(err)
		}
	}
	tmpdir := filepath.Join(backups, ".tmp")
	hidden := filepath.Join(tmpdir, "goanime-19990101T000000Z.dump")
	sentinel := filepath.Join(tmpdir, "sentinel")
	write(t, hidden, "must-keep")
	write(t, sentinel, "must-keep")
	// Крупный файл в .tmp не должен войти в размер этой копии.
	big := filepath.Join(tmpdir, "big.bin")
	if err := os.WriteFile(big, make([]byte, 1024*1024), 0o600); err != nil {
		t.Fatal(err)
	}

	env := backupScriptEnv(t, root, backups, status, "BACKUP_OFFSITE=0", "BACKUP_KEEP=2")
	if code, out := runBackup(t, root, backups, env); code != 0 {
		t.Fatalf("бэкап: %d\n%s", code, out)
	}
	if _, err := os.Stat(hidden); err != nil {
		t.Fatalf("ротация удалила файл в .tmp: %v", err)
	}
	if _, err := os.Stat(sentinel); err != nil {
		t.Fatalf("ротация удалила sentinel в .tmp: %v", err)
	}
	if _, err := os.Stat(filepath.Join(backups, old[0])); !os.IsNotExist(err) {
		t.Fatalf("должна была ротироваться %s: %v", old[0], err)
	}
	if _, err := os.Stat(filepath.Join(backups, old[1])); !os.IsNotExist(err) {
		t.Fatalf("должна была ротироваться %s: %v", old[1], err)
	}
	if _, err := os.Stat(filepath.Join(backups, old[2])); err != nil {
		t.Fatalf("должна сохраниться %s: %v", old[2], err)
	}
	dumps, _ := filepath.Glob(filepath.Join(backups, "goanime-*.dump"))
	if len(dumps) != 2 {
		t.Fatalf("в корне должно остаться 2 дампа, есть %v", dumps)
	}
	st := metrics.ReadBackupStatus(status, time.Now())
	if !st.OK || st.SizeBytes <= 0 {
		t.Fatalf("метрики: %+v", st)
	}
	if st.SizeBytes >= 1024*1024 {
		t.Fatalf("размер копии включил файл из .tmp: %v", st.SizeBytes)
	}
}

// TestBackupScriptStagesOffTmp — регрессия: mktemp не указывает /tmp явно.
func TestBackupScriptStagesOffTmp(t *testing.T) {
	src, err := os.ReadFile("../../scripts/backup.sh")
	if err != nil {
		t.Fatal(err)
	}
	if regexp.MustCompile(`mktemp\s+[^\n]* /tmp/`).Match(src) {
		t.Fatal("scripts/backup.sh снова вызывает mktemp под /tmp")
	}
	unit, err := os.ReadFile("../../deploy/server/goanime-backup.service")
	if err != nil {
		t.Fatal(err)
	}
	u := string(unit)
	if !strings.Contains(u, "PrivateTmp=true") {
		t.Error("goanime-backup.service: нет PrivateTmp=true")
	}
	if !strings.Contains(u, "Environment=BACKUP_TMPDIR=/opt/anime_go/backups/.tmp") {
		t.Error("goanime-backup.service: нет BACKUP_TMPDIR на диске под backups/.tmp")
	}
	if !strings.Contains(u, "ReadWritePaths=/opt/anime_go/backups") {
		t.Error("goanime-backup.service: ReadWritePaths должен включать /opt/anime_go/backups")
	}
}

// TestBackupS3UploadCutoff — загрузка в S3 передаёт --s3-upload-cutoff
// (дефолт 1G, переопределяется BACKUP_S3_UPLOAD_CUTOFF); сверка скачиванием флаг не ставит.
func TestBackupS3UploadCutoff(t *testing.T) {
	root, backups, status := setupBackupRoot(t)
	logPath, remote := setupFakeOffsite(t, root)
	env := backupScriptEnv(t, root, backups, status,
		"BACKUP_OFFSITE=1",
		"BACKUP_OFFSITE_BUCKET=test-bucket",
		"BACKUP_FAKE_LOG="+logPath,
		"BACKUP_FAKE_REMOTE="+remote,
	)
	if code, out := runBackup(t, root, backups, env); code != 0 {
		t.Fatalf("бэкап+off-site: %d\n%s", code, out)
	}
	assertUploadCutoff(t, logPath, "1G")

	root2, backups2, status2 := setupBackupRoot(t)
	logPath2, remote2 := setupFakeOffsite(t, root2)
	env2 := backupScriptEnv(t, root2, backups2, status2,
		"BACKUP_OFFSITE=1",
		"BACKUP_OFFSITE_BUCKET=test-bucket",
		"BACKUP_S3_UPLOAD_CUTOFF=512M",
		"BACKUP_FAKE_LOG="+logPath2,
		"BACKUP_FAKE_REMOTE="+remote2,
	)
	if code, out := runBackup(t, root2, backups2, env2); code != 0 {
		t.Fatalf("бэкап+off-site с 512M: %d\n%s", code, out)
	}
	assertUploadCutoff(t, logPath2, "512M")
}

func assertUploadCutoff(t *testing.T, logPath, want string) {
	t.Helper()
	b, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatal(err)
	}
	var uploads, downloads int
	for _, line := range strings.Split(string(b), "\n") {
		if !strings.HasPrefix(line, "rclone copy ") {
			continue
		}
		hasCutoff := strings.Contains(line, "--s3-upload-cutoff "+want)
		if strings.Contains(line, "--s3-acl ") {
			uploads++
			if !hasCutoff {
				t.Errorf("загрузка без --s3-upload-cutoff %s:\n%s", want, line)
			}
		} else {
			downloads++
			if strings.Contains(line, "--s3-upload-cutoff") {
				t.Errorf("сверка не должна ставить --s3-upload-cutoff:\n%s", line)
			}
		}
	}
	if uploads != 1 || downloads != 1 {
		t.Fatalf("ожидали 1 загрузку и 1 сверку, получили %d/%d:\n%s", uploads, downloads, b)
	}
}
