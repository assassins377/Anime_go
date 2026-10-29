// Package config loads application settings from environment variables.
package config

import (
	"fmt"
	"os"
	"time"
)

// Config holds runtime settings. Secrets are never logged.
type Config struct {
	Addr            string
	DatabaseURL     string
	ReadTimeout     time.Duration
	WriteTimeout    time.Duration
	IdleTimeout     time.Duration
	ShutdownTimeout time.Duration
	BodyLimit       string
	FlagsPath       string
}

// Load reads configuration from the environment with safe defaults.
func Load() (Config, error) {
	c := Config{
		Addr:        getenv("APP_ADDR", "127.0.0.1:8080"),
		DatabaseURL: os.Getenv("DATABASE_URL"),
		BodyLimit:   getenv("APP_BODY_LIMIT", "1M"),
		FlagsPath:   getenv("APP_FLAGS", "config/flags.yaml"),
	}
	var err error
	if c.ReadTimeout, err = dur("APP_READ_TIMEOUT", 10*time.Second); err != nil {
		return c, err
	}
	if c.WriteTimeout, err = dur("APP_WRITE_TIMEOUT", 15*time.Second); err != nil {
		return c, err
	}
	if c.IdleTimeout, err = dur("APP_IDLE_TIMEOUT", 60*time.Second); err != nil {
		return c, err
	}
	if c.ShutdownTimeout, err = dur("APP_SHUTDOWN_TIMEOUT", 10*time.Second); err != nil {
		return c, err
	}
	return c, nil
}

func getenv(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}

func dur(k string, def time.Duration) (time.Duration, error) {
	v := os.Getenv(k)
	if v == "" {
		return def, nil
	}
	d, err := time.ParseDuration(v)
	if err != nil {
		return 0, fmt.Errorf("config: %s: %w", k, err)
	}
	return d, nil
}
