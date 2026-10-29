package config

import (
	"testing"
	"time"
)

func TestLoadDefaultsAndOverride(t *testing.T) {
	t.Setenv("APP_READ_TIMEOUT", "3s")
	c, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if c.ReadTimeout != 3*time.Second || c.WriteTimeout != 15*time.Second {
		t.Fatalf("unexpected timeouts: %+v", c)
	}
	t.Setenv("APP_READ_TIMEOUT", "bad")
	if _, err := Load(); err == nil {
		t.Fatal("expected error for bad duration")
	}
}
