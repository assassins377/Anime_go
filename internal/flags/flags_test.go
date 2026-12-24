package flags

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func load(t *testing.T, yaml string) (File, error) {
	t.Helper()
	p := filepath.Join(t.TempDir(), "flags.yaml")
	if err := os.WriteFile(p, []byte(yaml), 0o600); err != nil {
		t.Fatal(err)
	}
	return Load(p)
}

// Флаг выше current_level включается только с письменным исключением (docs/spec/rules.md).
func TestLoadLevelException(t *testing.T) {
	cases := []struct {
		name, yaml, err string
	}{
		{"выше уровня без исключения", "current_level: L1\nflags:\n  x:\n    level: L3\n    default: true\n", "без письменного исключения"},
		{"исключение без срока", "current_level: L1\nflags:\n  x:\n    level: L3\n    default: true\n    exception: docs/adr/x.md\n", "вместе"},
		{"неверная дата", "current_level: L1\nflags:\n  x:\n    level: L3\n    default: true\n    exception: docs/adr/x.md\n    exception_until: 11.02.2027\n", "exception_until"},
		{"с исключением", "current_level: L1\nflags:\n  x:\n    level: L3\n    default: true\n    exception: docs/adr/x.md\n    exception_until: \"2027-02-11\"\n", ""},
		{"выше уровня, выключен", "current_level: L1\nflags:\n  x:\n    level: L4\n    default: false\n", ""},
		{"на уровне", "current_level: L3\nflags:\n  x:\n    level: L3\n    default: true\n", ""},
	}
	for _, c := range cases {
		f, err := load(t, c.yaml)
		switch {
		case c.err == "" && err != nil:
			t.Errorf("%s: %v", c.name, err)
		case c.err != "" && (err == nil || !strings.Contains(err.Error(), c.err)):
			t.Errorf("%s: ошибка %v, ждали %q", c.name, err, c.err)
		case c.err == "" && !f.Enabled("x") && strings.Contains(c.yaml, "default: true"):
			t.Errorf("%s: флаг не включён", c.name)
		}
	}
}

func TestProjectFlagsLoad(t *testing.T) {
	f, err := Load("../../config/flags.yaml")
	if err != nil {
		t.Fatal(err)
	}
	// Решение владельца: выше уровня включены ratings (ADR 0032), auth_ui и feedback (ADR 0033), articles (ADR 0035), episode_comments и moderation (ADR 0037), pwa (ADR 0049), feedback_replies (ADR 0051); остальные — выключены.
	wantOn := map[string]bool{"ratings": true, "auth_ui": true, "feedback": true, "articles": true, "episode_comments": true, "moderation": true, "i18n_en": true, "i18n_en_content": true, "trending_auto": true, "watch_progress": true, "catalog_filters": true, "pwa": true, "feedback_replies": true, "public_profiles": true, "favorites": true, "watchlist": true, "popular_sort": true, "view_stats": true, "admin_passkey_login": true, "admin_action_passkey_confirm": true, "admin_role_management": true, "episode_notifications": true, "title_frames": true, "open_registration": true, "avatar_premoderation": true, "account_self_service": true, "oauth_login": true, "in_app_notifications": true, "user_mute": true, "social_feed": true}
	for name, fl := range f.Flags {
		if fl.Default != wantOn[name] {
			t.Errorf("флаг %s: default=%v, ждали %v", name, fl.Default, wantOn[name])
		}
		if fl.Default && f.AboveLevel(name) && fl.Exception == "" {
			t.Errorf("флаг %s включён выше текущего уровня без исключения", name)
		}
	}
	if f.Enabled("site_notice") {
		t.Error("site_notice должен быть выключен")
	}
}
