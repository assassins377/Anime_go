package deploytest

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"goanime/internal/metrics"
)

// rcloneCalls — подкоманды и строки rclone из журнала поддельных утилит.
func rcloneCalls(t *testing.T, logPath string) []string {
	t.Helper()
	b, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatal(err)
	}
	var calls []string
	for _, l := range strings.Split(string(b), "\n") {
		if strings.HasPrefix(l, "rclone ") {
			calls = append(calls, strings.TrimPrefix(l, "rclone "))
		}
	}
	return calls
}

// TestBackupAppendOnly — режим BACKUP_OFFSITE_APPEND_ONLY=1 (ADR 0089): ключу S3 нужны только List и Put.
// Скрипт не удаляет и не скачивает: нет purge/delete/sync/move, нет copy из S3, загрузка идёт с --s3-no-head,
// сверка — rclone md5sum по списку; ротацию делает lifecycle бакета. Метрики префиксов пишутся.
func TestBackupAppendOnly(t *testing.T) {
	root, backups, status := setupBackupRoot(t)
	logPath, remote := setupFakeOffsite(t, root)
	env := backupScriptEnv(t, root, backups, status,
		"BACKUP_OFFSITE=1",
		"BACKUP_OFFSITE_APPEND_ONLY=1",
		"BACKUP_OFFSITE_BUCKET=test-bucket",
		"BACKUP_FAKE_LOG="+logPath,
		"BACKUP_FAKE_REMOTE="+remote,
	)
	// Старые префиксы в «S3»: сервер их не трогает (удаляет lifecycle).
	for _, old := range []string{"20200101T000000Z", "20200102T000000Z"} {
		write(t, filepath.Join(remote, "test-bucket/goanime", old, "x.age"), "old")
	}
	code, out := runBackup(t, root, backups, env)
	if code != 0 {
		t.Fatalf("бэкап+off-site (дозапись): %d\n%s", code, out)
	}
	var uploads, md5s int
	for _, c := range rcloneCalls(t, logPath) {
		cmd := strings.Fields(c)[0]
		switch cmd {
		case "copy":
			if strings.Contains(c, " twc:") && !strings.Contains(c, "--s3-acl") {
				t.Errorf("скачивание из S3 в режиме дозаписи: %s", c)
			}
			if !strings.Contains(c, "--s3-no-head") {
				t.Errorf("загрузка без --s3-no-head: %s", c)
			}
			uploads++
		case "md5sum":
			md5s++
		case "lsf":
			if !strings.Contains(c, "--dirs-only") {
				t.Errorf("lsf без --dirs-only: %s", c)
			}
		default:
			t.Errorf("недопустимая команда rclone в режиме дозаписи: %s", c)
		}
	}
	if uploads != 1 || md5s != 1 {
		t.Fatalf("ожидали 1 загрузку и 1 сверку md5sum, получили %d/%d", uploads, md5s)
	}
	for _, old := range []string{"20200101T000000Z", "20200102T000000Z"} {
		if _, err := os.Stat(filepath.Join(remote, "test-bucket/goanime", old, "x.age")); err != nil {
			t.Errorf("старый префикс %s тронут: %v", old, err)
		}
	}
	if !strings.Contains(out, "режим только дозапись") {
		t.Errorf("нет строки о режиме:\n%s", out)
	}
	st := metrics.ReadBackupStatus(status, time.Now())
	if !st.OK || st.OffsiteSuccess <= 0 || st.OffsiteFailure != 0 || st.OffsiteSizeBytes <= 0 {
		t.Fatalf("метрики off-site: %+v", st)
	}
	if st.OffsitePrefixes != 3 {
		t.Errorf("префиксов %v, ждали 3 (2 старых + новый)", st.OffsitePrefixes)
	}
	want := float64(time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC).Unix())
	if st.OffsiteOldest != want {
		t.Errorf("самый старый префикс %v, ждали %v", st.OffsiteOldest, want)
	}
	if left := leftoverStaging(t, filepath.Join(backups, ".tmp")); len(left) != 0 {
		t.Fatalf("остался staging: %v", left)
	}
}

// TestBackupAppendOnlyMismatchFails — расхождение md5 в S3 — провал off-site; локальная копия остаётся.
func TestBackupAppendOnlyMismatchFails(t *testing.T) {
	root, backups, status := setupBackupRoot(t)
	logPath, remote := setupFakeOffsite(t, root)
	env := backupScriptEnv(t, root, backups, status,
		"BACKUP_OFFSITE=1",
		"BACKUP_OFFSITE_APPEND_ONLY=1",
		"BACKUP_OFFSITE_BUCKET=test-bucket",
		"BACKUP_FAKE_LOG="+logPath,
		"BACKUP_FAKE_REMOTE="+remote,
		"BACKUP_FAKE_CORRUPT=1",
	)
	code, out := runBackup(t, root, backups, env)
	if code == 0 || !strings.Contains(out, "сверка по списку") {
		t.Fatalf("ожидали провал сверки: %d\n%s", code, out)
	}
	if dumps, _ := filepath.Glob(filepath.Join(backups, "goanime-*.dump")); len(dumps) != 1 {
		t.Fatalf("локальная копия должна остаться: %v", dumps)
	}
	st := metrics.ReadBackupStatus(status, time.Now())
	if !st.OK || st.OffsiteFailure <= 0 || st.OffsiteSuccess != 0 {
		t.Fatalf("после провала: %+v", st)
	}
}

// TestBackupAppendOnlyDefaultOffAndValidated — по умолчанию режим выключен (prune и сверка скачиванием, как
// раньше); значение кроме 0/1 — ошибка.
func TestBackupAppendOnlyDefaultOffAndValidated(t *testing.T) {
	bk := read(t, "../../scripts/backup.sh")
	if !strings.Contains(bk, "BACKUP_OFFSITE_APPEND_ONLY:-0") {
		t.Fatal("режим дозаписи должен быть выключен по умолчанию")
	}
	root, backups, status := setupBackupRoot(t)
	logPath, remote := setupFakeOffsite(t, root)
	env := backupScriptEnv(t, root, backups, status,
		"BACKUP_OFFSITE=1",
		"BACKUP_OFFSITE_APPEND_ONLY=2",
		"BACKUP_OFFSITE_BUCKET=test-bucket",
		"BACKUP_FAKE_LOG="+logPath,
		"BACKUP_FAKE_REMOTE="+remote,
	)
	code, out := runBackup(t, root, backups, env)
	if code == 0 || !strings.Contains(out, "BACKUP_OFFSITE_APPEND_ONLY должен быть 0 или 1") {
		t.Fatalf("ожидали ошибку значения: %d\n%s", code, out)
	}
}

// TestS3WriterPolicy — шаблон политики ключа записи (deploy/server/s3-writer-policy.json, ADR 0089): Allow только
// List и Put (без Get и Delete), Deny на удаление и перенастройку, бакет — только плейсхолдер <БАКЕТ>.
func TestS3WriterPolicy(t *testing.T) {
	raw := read(t, "../../deploy/server/s3-writer-policy.json")
	var pol struct {
		Version   string
		Statement []struct {
			Sid, Effect string
			Action      []string
			Resource    []string
		}
	}
	if err := json.Unmarshal([]byte(raw), &pol); err != nil {
		t.Fatal(err)
	}
	if pol.Version != "2012-10-17" {
		t.Fatalf("версия политики %q", pol.Version)
	}
	allowed := map[string]bool{"s3:ListBucket": true, "s3:ListBucketMultipartUploads": true, "s3:PutObject": true,
		"s3:AbortMultipartUpload": true, "s3:ListMultipartUploadParts": true}
	denied := map[string]bool{}
	for _, s := range pol.Statement {
		for _, r := range s.Resource {
			if !strings.HasPrefix(r, "arn:aws:s3:::<БАКЕТ>") {
				t.Errorf("%s: ресурс %q без плейсхолдера <БАКЕТ>", s.Sid, r)
			}
			if s.Effect == "Allow" && strings.HasSuffix(r, "/*") && !strings.HasSuffix(r, "/goanime/*") {
				t.Errorf("%s: запись шире префикса goanime/: %q", s.Sid, r)
			}
		}
		for _, a := range s.Action {
			switch s.Effect {
			case "Allow":
				if !allowed[a] {
					t.Errorf("%s: Allow на лишнее действие %s", s.Sid, a)
				}
			case "Deny":
				denied[a] = true
			default:
				t.Errorf("%s: эффект %q", s.Sid, s.Effect)
			}
		}
	}
	for _, a := range []string{"s3:DeleteObject", "s3:DeleteObjectVersion", "s3:BypassGovernanceRetention",
		"s3:PutObjectRetention", "s3:PutBucketVersioning", "s3:PutLifecycleConfiguration", "s3:PutBucketPolicy", "s3:DeleteBucket"} {
		if !denied[a] {
			t.Errorf("в политике нет Deny %s", a)
		}
	}
}

// TestNoRealBucketIDInDocs — идентификатор бакета не хранится в репозитории: пример env и документы — плейсхолдер.
func TestNoRealBucketIDInDocs(t *testing.T) {
	uuid := regexp.MustCompile(`[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}`)
	env := read(t, "../../deploy/server/backup-offsite.env.example")
	if m := regexp.MustCompile(`(?m)^BACKUP_OFFSITE_BUCKET=(.*)$`).FindStringSubmatch(env); m == nil || m[1] != "<БАКЕТ>" {
		t.Errorf("backup-offsite.env.example: BACKUP_OFFSITE_BUCKET должен быть плейсхолдером <БАКЕТ>")
	}
	for _, f := range []string{"docs/runbooks/backup-restore.md", "docs/adr/0028-l3-hardening-o2-o4.md",
		"docs/adr/0089-s3-append-only-backups.md", "deploy/server/backup-offsite.env.example"} {
		for i, line := range strings.Split(read(t, "../../"+f), "\n") {
			if uuid.MatchString(line) && regexp.MustCompile(`(?i)(бакет|bucket|s3://)`).MatchString(line) {
				t.Errorf("%s:%d: похоже на идентификатор бакета — замените плейсхолдером <БАКЕТ>", f, i+1)
			}
		}
	}
}
