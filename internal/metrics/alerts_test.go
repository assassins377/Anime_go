package metrics

import (
	"bytes"
	"context"
	"os"
	"regexp"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// TestAlertRulesReferenceExportedMetrics — правила разбираются и ссылаются только на метрики реестра
// (кроме up и неподключённой метрики бэкапа, помеченной wired=false). promtool здесь не используется.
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
	r.Disks = map[string]string{"hls": t.TempDir()}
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
		for _, m := range names.FindAllString(rule.Expr, -1) {
			if rule.Labels["wired"] == "false" {
				continue
			}
			if !strings.Contains(out.String(), "\n"+m) && !strings.Contains(out.String(), "\n"+m+"{") && !strings.Contains(out.String(), m+"_bucket") {
				t.Errorf("%s: метрика %s не экспортируется", rule.Alert, m)
			}
		}
	}
	for _, need := range []string{"GoanimeHigh5xx", "GoanimeDBPoolExhausted", "GoanimeMediaQueueLag", "GoanimeDiskPressure", "GoanimeMediaFailures", "GoanimeBackupStale"} {
		if !seen[need] {
			t.Errorf("нет алерта %s (spec L3)", need)
		}
	}
}
