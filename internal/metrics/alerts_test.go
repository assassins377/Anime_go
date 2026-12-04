package metrics

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// TestAlertRulesReferenceExportedMetrics — правила разбираются и ссылаются только на метрики реестра
// (кроме up). Правил-заготовок (wired=false) больше нет (ADR 0028). Синтаксис и поведение — TestAlertRulesPromtool.
func TestAlertRulesReferenceExportedMetrics(t *testing.T) {
	b, err := os.ReadFile("../../deploy/monitoring/alerts.yml")
	if err != nil {
		t.Fatal(err)
	}
	var f struct {
		Groups []struct {
			Name  string
			Rules []struct {
				Alert, Expr, For string
				Labels           map[string]string
				Annotations      map[string]string
			}
		}
	}
	if err := yaml.Unmarshal(b, &f); err != nil || len(f.Groups) != 1 || len(f.Groups[0].Rules) < 10 {
		t.Fatalf("разбор: %v", err)
	}
	r := New()
	r.Ready = func(context.Context) bool { return true }
	r.Pool = func() PoolStat { return PoolStat{} }
	r.Queue = func(context.Context) (QueueStat, error) { return QueueStat{}, nil }
	r.PendingOld = func(context.Context) (int64, error) { return 0, nil }
	r.Retention = func(context.Context) (RetentionStat, error) { return RetentionStat{}, nil }
	r.Disks = map[string]string{"hls": t.TempDir()}
	r.BackupFile = writeBackupFile(t, "goanime_backup_last_success_timestamp_seconds 1700000000\n")
	r.Observe("/", "GET", 200, 0)
	var out bytes.Buffer
	r.Write(context.Background(), &out)
	names := regexp.MustCompile(`goanime_[a-z_]+`)
	seen := map[string]bool{}
	for _, rule := range f.Groups[0].Rules {
		if rule.Alert == "" || rule.Expr == "" || rule.Labels["severity"] == "" || rule.Annotations["summary"] == "" || seen[rule.Alert] {
			t.Fatalf("неполное или повторное правило %+v", rule)
		}
		seen[rule.Alert] = true
		if rule.Labels["wired"] != "" {
			t.Errorf("%s: метка wired — правило должно быть подключено (ADR 0028)", rule.Alert)
		}
		for _, m := range names.FindAllString(rule.Expr, -1) {
			// goanime_geoip_* и goanime_restore_test_* пишет скрипт в textfile node_exporter, приложение их не отдаёт.
			if strings.HasPrefix(m, "goanime_geoip_") || strings.HasPrefix(m, "goanime_restore_test_") {
				continue
			}
			if !strings.Contains(out.String(), "\n"+m) && !strings.Contains(out.String(), "\n"+m+"{") && !strings.Contains(out.String(), m+"_bucket") {
				t.Errorf("%s: метрика %s не экспортируется", rule.Alert, m)
			}
		}
	}
	for _, need := range []string{"GoanimeHigh5xx", "GoanimeDBPoolExhausted", "GoanimeMediaQueueLag", "GoanimeDiskPressure", "GoanimeRootFilesystemLow", "GoanimeMediaFailures", "GoanimeBackupStale", "GoanimeBackupFailed", "GoanimeBackupStatusDown", "GoanimeBackupOffsiteFailed", "GoanimeBackupOffsiteStale", "GoanimeGeoIPUpdateFailed", "GoanimeGeoIPUpdateStale", "GoanimeRestoreTestFailed", "GoanimeRestoreTestDiskSkip", "GoanimeRestoreTestStale", "GoanimeAvatarPendingStale"} {
		if !seen[need] {
			t.Errorf("нет алерта %s (spec L3)", need)
		}
	}
}

// TestAlertRulesPromtool — promtool check rules и модульные тесты правил deploy/monitoring/alerts_test.yml,
// синтаксис примера prometheus.yml. Без promtool — пропуск; REQUIRE_PROMTOOL=1 (CI) — обязателен.
func TestAlertRulesPromtool(t *testing.T) {
	pt, err := exec.LookPath("promtool")
	if err != nil {
		if os.Getenv("REQUIRE_PROMTOOL") == "1" {
			t.Fatal("promtool не найден, а REQUIRE_PROMTOOL=1")
		}
		t.Skip("promtool не установлен")
	}
	for _, args := range [][]string{{"check", "rules", "alerts.yml"}, {"test", "rules", "alerts_test.yml"}, {"test", "rules", "alerts_geoip_test.yml"}, {"test", "rules", "alerts_restore_test.yml"}, {"test", "rules", "alerts_retention_test.yml"}, {"check", "config", "--syntax-only", "prometheus.yml"}} {
		cmd := exec.Command(pt, args...)
		cmd.Dir = "../../deploy/monitoring"
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Errorf("promtool %v: %v\n%s", args, err, out)
		}
	}
}
