package main

import (
	"strings"
	"testing"
)

// TestMediaUploadsKillSwitch — MEDIA_UPLOADS=false: загрузка видео отклоняется до любых действий (ADR 0013).
func TestMediaUploadsKillSwitch(t *testing.T) {
	t.Setenv("MEDIA_UPLOADS", "false")
	t.Setenv("APP_MEDIA_DIR", t.TempDir())
	err := mediaImport("", []string{"1", "/nonexistent"})
	if err == nil || !strings.Contains(err.Error(), "MEDIA_UPLOADS=false") {
		t.Fatalf("ожидался отказ: %v", err)
	}
}
