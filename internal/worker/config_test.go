package worker

import (
	"strings"
	"testing"
	"time"
)

func env(m map[string]string) func(string) string { return func(k string) string { return m[k] } }

func TestLoadConfig(t *testing.T) {
	base := map[string]string{"WORKER_DATABASE_URL": "postgres://w:secret@h/db", "APP_MEDIA_DIR": "/srv/media"}
	c, err := LoadConfig(env(base))
	if err != nil || !c.Processing || c.Poll != 2*time.Second || c.Tools.FFprobe != "/usr/bin/ffprobe" || c.Env != "dev" {
		t.Fatalf("по умолчанию: %+v %v", c, err)
	}
	off := map[string]string{"MEDIA_PROCESSING": "false"}
	for k, v := range base {
		off[k] = v
	}
	if c, err := LoadConfig(env(off)); err != nil || c.Processing {
		t.Fatalf("выключатель: %+v %v", c, err)
	}
	for name, m := range map[string]map[string]string{
		"нет DSN":      {"APP_MEDIA_DIR": "/srv/media"},
		"нет каталога": {"WORKER_DATABASE_URL": "postgres://w:secret@h/db"},
		"выключатель":  {"WORKER_DATABASE_URL": "postgres://w:secret@h/db", "APP_MEDIA_DIR": "/m", "MEDIA_PROCESSING": "maybe"},
		"опрос":        {"WORKER_DATABASE_URL": "postgres://w:secret@h/db", "APP_MEDIA_DIR": "/m", "MEDIA_POLL_INTERVAL": "1h"},
		"env":          {"WORKER_DATABASE_URL": "postgres://w:secret@h/db", "APP_MEDIA_DIR": "/m", "APP_ENV": "prod"},
	} {
		_, err := LoadConfig(env(m))
		if err == nil {
			t.Errorf("%s: принято", name)
		} else if strings.Contains(err.Error(), "secret") {
			t.Errorf("%s: пароль в ошибке: %v", name, err)
		}
	}
}
