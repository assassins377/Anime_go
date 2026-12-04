package metrics

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func writeBackupFile(t *testing.T, s string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "backup.prom")
	if err := os.WriteFile(p, []byte(s), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestReadBackupStatus(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	good := "# HELP x\n# TYPE x gauge\ngoanime_backup_last_success_timestamp_seconds 1799990000\ngoanime_backup_last_failure_timestamp_seconds 0\ngoanime_backup_last_size_bytes 12345\n"
	if st := ReadBackupStatus(writeBackupFile(t, good), now); !st.OK || st.LastSuccess != 1799990000 || st.SizeBytes != 12345 {
		t.Fatalf("%+v", st)
	}
	withOff := good + "goanime_backup_offsite_last_success_timestamp_seconds 1799990100\ngoanime_backup_offsite_last_failure_timestamp_seconds 0\ngoanime_backup_offsite_last_size_bytes 99\n"
	if st := ReadBackupStatus(writeBackupFile(t, withOff), now); !st.OK || st.OffsiteSuccess != 1799990100 || st.OffsiteSizeBytes != 99 {
		t.Fatalf("offsite: %+v", st)
	}
	withPfx := withOff + "goanime_backup_offsite_prefixes 31\ngoanime_backup_offsite_oldest_timestamp_seconds 1797000000\n"
	if st := ReadBackupStatus(writeBackupFile(t, withPfx), now); !st.OK || st.OffsitePrefixes != 31 || st.OffsiteOldest != 1797000000 {
		t.Fatalf("префиксы off-site: %+v", st)
	}
	for name, s := range map[string]string{
		"нет успеха":      "goanime_backup_last_success_timestamp_seconds 0\n",
		"будущее":         "goanime_backup_last_success_timestamp_seconds 1900000000\n",
		"чужая метрика":   "goanime_backup_last_success_timestamp_seconds 1799990000\nevil_metric{a=\"b\"} 1\n",
		"метки":           "goanime_backup_last_success_timestamp_seconds{x=\"y\"} 1799990000\n",
		"не число":        "goanime_backup_last_success_timestamp_seconds abc\n",
		"отрицательное":   "goanime_backup_last_success_timestamp_seconds -5\n",
		"NaN":             "goanime_backup_last_success_timestamp_seconds NaN\n",
		"лишнее поле":     "goanime_backup_last_success_timestamp_seconds 1799990000 123\n",
		"слишком большой": strings.Repeat("# x\n", BackupMaxFile) + "goanime_backup_last_success_timestamp_seconds 1799990000\n",
	} {
		if st := ReadBackupStatus(writeBackupFile(t, s), now); st.OK {
			t.Errorf("%s: принят %+v", name, st)
		}
	}
	if st := ReadBackupStatus(filepath.Join(t.TempDir(), "нет"), now); st.OK {
		t.Fatal("нет файла")
	}
}

// TestBackupMetricsExport — при scrape публикуются только разобранные числа; без файла — status_up 0.
func TestBackupMetricsExport(t *testing.T) {
	r := New()
	r.BackupFile = writeBackupFile(t, "goanime_backup_last_success_timestamp_seconds 1700000000\ngoanime_backup_last_size_bytes 42\n")
	var b bytes.Buffer
	r.Write(context.Background(), &b)
	out := b.String()
	for _, want := range []string{"\ngoanime_backup_last_success_timestamp_seconds 1.7e+09\n", "\ngoanime_backup_last_size_bytes 42\n", "\ngoanime_backup_offsite_last_success_timestamp_seconds 0\n", "\ngoanime_backup_offsite_prefixes 0\n", "\ngoanime_backup_status_up 1\n"} {
		if !strings.Contains(out, want) {
			t.Errorf("нет %q:\n%s", want, out)
		}
	}
	r.BackupFile = filepath.Join(t.TempDir(), "нет")
	b.Reset()
	r.Write(context.Background(), &b)
	if !strings.Contains(b.String(), "\ngoanime_backup_status_up 0\n") || strings.Contains(b.String(), "last_success") {
		t.Fatalf("без файла:\n%s", b.String())
	}
	b.Reset()
	New().Write(context.Background(), &b)
	if strings.Contains(b.String(), "goanime_backup") {
		t.Fatal("без APP_BACKUP_STATUS_FILE метрик бэкапа быть не должно")
	}
}
