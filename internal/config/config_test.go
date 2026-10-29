package config

import (
	"testing"
	"time"
)

func base(t *testing.T) {
	t.Helper()
	t.Setenv("APP_ENV", "dev")
	t.Setenv("APP_STATIC_DIR", t.TempDir())
}

func TestLoadDefaultsAndOverride(t *testing.T) {
	base(t)
	t.Setenv("APP_READ_TIMEOUT", "3s")
	c, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if c.ReadTimeout != 3*time.Second || c.WriteTimeout != 15*time.Second || c.ReadHeaderTimeout() != 3*time.Second {
		t.Fatalf("unexpected timeouts: %+v", c)
	}
	if c.Addr != "127.0.0.1:8081" {
		t.Fatalf("default addr %q", c.Addr)
	}
	t.Setenv("APP_READ_TIMEOUT", "30s")
	if c, _ = Load(); c.ReadHeaderTimeout() != 5*time.Second {
		t.Fatalf("read header timeout %v", c.ReadHeaderTimeout())
	}
}

func TestLoadRejectsInvalid(t *testing.T) {
	cases := map[string][2]string{
		"no env":         {"APP_ENV", ""},
		"bad env":        {"APP_ENV", "prod"},
		"bad duration":   {"APP_READ_TIMEOUT", "bad"},
		"zero timeout":   {"APP_WRITE_TIMEOUT", "0s"},
		"neg timeout":    {"APP_IDLE_TIMEOUT", "-1s"},
		"bad limit":      {"APP_BODY_LIMIT", "1MB"},
		"zero limit":     {"APP_BODY_LIMIT", "0"},
		"missing static": {"APP_STATIC_DIR", "/nonexistent/static"},
	}
	for name, kv := range cases {
		t.Run(name, func(t *testing.T) {
			base(t)
			t.Setenv(kv[0], kv[1])
			if _, err := Load(); err == nil {
				t.Fatalf("ожидалась ошибка для %s=%q", kv[0], kv[1])
			}
		})
	}
}
