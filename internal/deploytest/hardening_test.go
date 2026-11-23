package deploytest

import (
	"os"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"goanime/internal/avatar"
)

func readFile(t *testing.T, p string) string {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// unitValues — все значения директивы (без комментариев).
func unitValues(unit, key string) []string {
	var out []string
	for _, l := range strings.Split(unit, "\n") {
		l = strings.TrimSpace(l)
		if k, v, ok := strings.Cut(l, "="); ok && !strings.HasPrefix(l, "#") && k == key {
			out = append(out, v)
		}
	}
	return out
}

// TestWebUnitHardening — аудит 2026-11-23, С1 (ADR 0071): песочница goanime.service не ослабевает незаметно.
func TestWebUnitHardening(t *testing.T) {
	u := readFile(t, "../../deploy/server/goanime.service")
	want := map[string]string{
		"User": "goanime", "NoNewPrivileges": "true", "ProtectSystem": "strict", "ProtectHome": "true",
		"PrivateTmp": "true", "PrivateDevices": "true", "CapabilityBoundingSet": "", "AmbientCapabilities": "",
		"ProtectKernelTunables": "true", "ProtectKernelModules": "true", "ProtectKernelLogs": "true",
		"ProtectControlGroups": "true", "ProtectClock": "true", "ProtectHostname": "true", "ProtectProc": "invisible",
		"RestrictNamespaces": "true", "RestrictRealtime": "true", "RestrictSUIDSGID": "true", "LockPersonality": "true",
		"MemoryDenyWriteExecute": "true", "SystemCallArchitectures": "native", "SystemCallErrorNumber": "EPERM",
		"RestrictAddressFamilies": "AF_INET AF_INET6 AF_UNIX", "RemoveIPC": "true", "KeyringMode": "private",
		"ReadWritePaths": "/opt/anime_go/media/uploads", "ReadOnlyPaths": "/opt/anime_go",
	}
	for k, v := range want {
		got := unitValues(u, k)
		if len(got) != 1 || got[0] != v {
			t.Errorf("%s=%q, ожидалось ровно %q", k, got, v)
		}
	}
	sc := strings.Join(unitValues(u, "SystemCallFilter"), " ")
	if sc != "@system-service ~@privileged" {
		t.Errorf("SystemCallFilter: %q", sc)
	}
	inacc := strings.Join(unitValues(u, "InaccessiblePaths"), " ")
	for _, p := range []string{"-/opt/anime_go/media/sources", "-/run/caddy"} {
		if !strings.Contains(inacc, p) {
			t.Errorf("InaccessiblePaths без %s: %q", p, inacc)
		}
	}
	if len(unitValues(u, "MemoryMax")) != 1 || len(unitValues(u, "TasksMax")) != 1 {
		t.Error("нет MemoryMax/TasksMax")
	}
}

// TestCaddyHardening — аудит 2026-11-23, С2/Н1/Н2 (ADR 0071).
func TestCaddyHardening(t *testing.T) {
	cf := readFile(t, "../../deploy/server/Caddyfile")
	if !regexp.MustCompile(`(?m)^\tadmin unix//run/caddy/admin\.sock$`).MatchString(cf) {
		t.Error("admin API Caddy не на unix-сокете /run/caddy/admin.sock")
	}
	if strings.Contains(cf, "2019") {
		t.Error("в Caddyfile упоминается TCP-порт admin API 2019")
	}
	dropin := readFile(t, "../../deploy/server/caddy-admin-socket.conf")
	for _, w := range []string{"RuntimeDirectory=caddy", "RuntimeDirectoryMode=0750"} {
		if !strings.Contains(dropin, w) {
			t.Errorf("drop-in без %s", w)
		}
	}
	m := regexp.MustCompile(`Strict-Transport-Security "([^"]+)"`).FindStringSubmatch(cf)
	if m == nil || !strings.Contains(m[1], "includeSubDomains") || strings.Contains(m[1], "preload") {
		t.Errorf("HSTS: %v (нужен includeSubDomains, без preload — ADR 0071)", m)
	}
	// Лимит Caddy для аватара не меньше лимита приложения (avatarBodyMax = MaxBytes + 64 КБ).
	if !regexp.MustCompile(`(?s)@avatar \{\s*method POST\s*path /account/profile/avatar\s*\}`).MatchString(cf) {
		t.Fatal("нет matcher @avatar для POST /account/profile/avatar")
	}
	lm := regexp.MustCompile(`(?s)request_body @avatar \{\s*max_size (\d+)MB\s*\}`).FindStringSubmatch(cf)
	if lm == nil {
		t.Fatal("нет request_body @avatar")
	}
	mb, _ := strconv.Atoi(lm[1])
	if int64(mb)<<20 < int64(avatar.MaxBytes)+64<<10 {
		t.Errorf("лимит Caddy для аватара %d МБ меньше лимита приложения", mb)
	}
}
