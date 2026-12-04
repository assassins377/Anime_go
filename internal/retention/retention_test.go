package retention

import (
	"encoding/json"
	"strings"
	"testing"
)

func env(m map[string]string) func(string) string { return func(k string) string { return m[k] } }

func TestFromEnvDefaults(t *testing.T) {
	p, err := FromEnv(env(nil))
	if err != nil || p != Defaults {
		t.Fatalf("%+v %v", p, err)
	}
	if Defaults.CommentDays != 30 || Defaults.ReportDays != 365 || Defaults.FeedbackDays != 365 ||
		Defaults.FeedbackSpamDays != 30 || Defaults.AppealDays != 365 || Defaults.Batch != 500 {
		t.Fatalf("значения по умолчанию изменились — обнови /privacy, .env.example и юнит: %+v", Defaults)
	}
}

func TestFromEnvOverrideAndBounds(t *testing.T) {
	p, err := FromEnv(env(map[string]string{"RETENTION_COMMENT_DELETED_DAYS": " 14 ", "RETENTION_BATCH": "100"}))
	if err != nil || p.CommentDays != 14 || p.Batch != 100 || p.FeedbackDays != 365 {
		t.Fatalf("%+v %v", p, err)
	}
	for k, v := range map[string]string{
		"RETENTION_COMMENT_DELETED_DAYS": "6", "RETENTION_COMMENT_REPORT_DAYS": "29", "RETENTION_FEEDBACK_DAYS": "0",
		"RETENTION_FEEDBACK_SPAM_DAYS": "-1", "RETENTION_APPEAL_DAYS": "x", "RETENTION_BATCH": "9999",
	} {
		if _, err := FromEnv(env(map[string]string{k: v})); err == nil || !strings.Contains(err.Error(), k) {
			t.Errorf("%s=%s: ожидалась ошибка, got %v", k, v, err)
		}
	}
}

func TestDetailsRoundTrip(t *testing.T) {
	r := Result{"episode_comments": 3, "feedback_spam": 1}
	b, err := json.Marshal(Details(r, Defaults))
	if err != nil {
		t.Fatal(err)
	}
	got, err := ParseDetails(append(b[:len(b)-1], []byte(`,"x":1}`)...))
	if err != nil || got["episode_comments"] != 3 || got["feedback_spam"] != 1 || got.Total() != 4 || len(got) != len(Kinds) {
		t.Fatalf("%v %v", got, err)
	}
	if s := got.String(); !strings.HasPrefix(s, "episode_comments=3 article_comments=0 ") {
		t.Fatal(s)
	}
	if len(steps) != len(Kinds) {
		t.Fatal("steps и Kinds рассинхронизированы")
	}
	for i, s := range steps {
		if s.kind != Kinds[i] {
			t.Fatalf("порядок: %s != %s", s.kind, Kinds[i])
		}
	}
}
