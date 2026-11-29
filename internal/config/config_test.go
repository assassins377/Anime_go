package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func base(t *testing.T) {
	t.Helper()
	// Окружение разработчика (make подключает .env) не влияет на тесты: все APP_* — пустые.
	for _, kv := range os.Environ() {
		if k, _, _ := strings.Cut(kv, "="); strings.HasPrefix(k, "APP_") {
			t.Setenv(k, "")
		}
	}
	t.Setenv("APP_ENV", "dev")
	t.Setenv("APP_STATIC_DIR", t.TempDir())
	// Тестовый ключ барьера (не секрет production); без него Load не стартует (ADR 0084).
	t.Setenv("APP_AGE_KEY", "MDEyMzQ1Njc4OWFiY2RlZjAxMjM0NTY3ODlhYmNkZWY=")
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
	base(t)
	cases := map[string][2]string{
		"no env":          {"APP_ENV", ""},
		"bad env":         {"APP_ENV", "prod"},
		"bad duration":    {"APP_READ_TIMEOUT", "bad"},
		"zero timeout":    {"APP_WRITE_TIMEOUT", "0s"},
		"neg timeout":     {"APP_IDLE_TIMEOUT", "-1s"},
		"bad limit":       {"APP_BODY_LIMIT", "1MB"},
		"zero limit":      {"APP_BODY_LIMIT", "0"},
		"missing static":  {"APP_STATIC_DIR", "/nonexistent/static"},
		"bad rps":         {"APP_RATE_RPS", "x"},
		"neg rps":         {"APP_RATE_RPS", "-1"},
		"zero burst":      {"APP_RATE_BURST", "0"},
		"huge clients":    {"APP_RATE_MAX_CLIENTS", "99999999"},
		"bad query to":    {"APP_QUERY_TIMEOUT", "0s"},
		"contact no at":   {"APP_CONTACT_EMAIL", "owner.example.org"},
		"contact name":    {"APP_CONTACT_EMAIL", "Owner <owner@example.org>"},
		"contact quote":   {"APP_CONTACT_EMAIL", `o"x@example.org`},
		"contact no tld":  {"APP_CONTACT_EMAIL", "owner@localhost"},
		"contact query":   {"APP_CONTACT_EMAIL", "owner@example.org?subject=x"},
		"bad publication": {"APP_PUBLICATION", "off"},
		"metrics public":  {"APP_METRICS_ADDR", "0.0.0.0:9101"},
		"metrics any":     {"APP_METRICS_ADDR", ":9101"},
		"metrics name":    {"APP_METRICS_ADDR", "localhost:9101"},
		"metrics lan":     {"APP_METRICS_ADDR", "192.168.1.5:9101"},
		"metrics noport":  {"APP_METRICS_ADDR", "127.0.0.1"},
		"metrics port0":   {"APP_METRICS_ADDR", "127.0.0.1:0"},
		"metrics as app":  {"APP_METRICS_ADDR", "127.0.0.1:8081"},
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

func TestBaseURLAndHSTS(t *testing.T) {
	base(t)
	t.Setenv("APP_ENV", "dev")
	t.Setenv("APP_STATIC_DIR", ".")
	for _, c := range []struct {
		base, hsts, env string
		ok              bool
	}{
		{"http://127.0.0.1:8081", "", "dev", true},
		{"https://example.org/", "true", "production", true},
		{"ftp://x", "", "dev", false},
		{"https://example.org/path", "", "dev", false},
		{"http://example.org", "", "production", false},
		{"http://example.org", "true", "staging", false},
	} {
		t.Setenv("APP_BASE_URL", c.base)
		t.Setenv("APP_HSTS", c.hsts)
		t.Setenv("APP_ENV", c.env)
		cfg, err := Load()
		if (err == nil) != c.ok {
			t.Errorf("%+v: err=%v", c, err)
		}
		if err == nil && strings.HasSuffix(cfg.BaseURL, "/") {
			t.Errorf("BaseURL с завершающим /: %q", cfg.BaseURL)
		}
	}
}

func TestRateAndQueryDefaults(t *testing.T) {
	base(t)
	c, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if c.RateRPS != 2 || c.RateBurst != 20 || c.RateMaxClients != 10000 || !c.TrustLoopbackProxy ||
		c.QueryTimeout != 3*time.Second || c.SlowQuery != 200*time.Millisecond || c.FacetTTL != time.Minute {
		t.Fatalf("%+v", c)
	}
	t.Setenv("APP_RATE_RPS", "0")
	t.Setenv("APP_TRUST_LOOPBACK_PROXY", "false")
	if c, err = Load(); err != nil || c.RateRPS != 0 || c.TrustLoopbackProxy {
		t.Fatalf("%+v %v", c, err)
	}
}

func TestAdminFlag(t *testing.T) {
	base(t)
	t.Setenv("APP_ENV", "dev")
	t.Setenv("APP_ADMIN", "")
	t.Setenv("APP_DATABASE_URL", "") // в CI задан глобально
	t.Setenv("APP_STATIC_DIR", t.TempDir())
	if c, err := Load(); err != nil || c.Admin {
		t.Fatalf("по умолчанию вход администратора выключен: %v %v", c.Admin, err)
	}
	t.Setenv("APP_ADMIN", "true")
	if _, err := Load(); err == nil {
		t.Fatal("APP_ADMIN=true без APP_DATABASE_URL принят")
	}
	t.Setenv("APP_DATABASE_URL", "postgres://u@127.0.0.1/x")
	t.Setenv("APP_TOTP_KEY", "")
	if _, err := Load(); err == nil {
		t.Fatal("APP_ADMIN=true без APP_TOTP_KEY принят")
	}
	t.Setenv("APP_TOTP_KEY", "c2hvcnQ=")
	if _, err := Load(); err == nil {
		t.Fatal("короткий APP_TOTP_KEY принят")
	}
	for _, bad := range []string{"не base64!", "MDEyMzQ1Njc4OWFiY2RlZjAxMjM0NTY3ODlhYmNkZWYx", "MDEyMzQ1Njc4OWFiY2RlZjAxMjM0NTY3ODlhYmNkZQ=="} {
		t.Setenv("APP_TOTP_KEY", bad) // не base64 / 33 байта / 31 байт
		if _, err := Load(); err == nil || strings.Contains(err.Error(), bad) {
			t.Fatalf("APP_TOTP_KEY %q: %v (принят или значение попало в ошибку)", bad, err)
		}
	}
	t.Setenv("APP_TOTP_KEY", "MDEyMzQ1Njc4OWFiY2RlZjAxMjM0NTY3ODlhYmNkZWY=")
	if c, err := Load(); err != nil || !c.Admin || len(c.TOTPKey) != 32 {
		t.Fatalf("APP_ADMIN=true: %v %v", c.Admin, err)
	}
	t.Setenv("APP_ADMIN", "yes")
	if _, err := Load(); err == nil {
		t.Fatal("APP_ADMIN=yes принят")
	}
}

func TestLoadContactEmail(t *testing.T) {
	base(t)
	c, err := Load()
	if err != nil || c.ContactEmail != "" {
		t.Fatalf("по умолчанию контакта нет: %q, %v", c.ContactEmail, err)
	}
	t.Setenv("APP_CONTACT_EMAIL", " owner+site@mail.example.org ")
	if c, err = Load(); err != nil || c.ContactEmail != "owner+site@mail.example.org" {
		t.Fatalf("контакт %q, %v", c.ContactEmail, err)
	}
	t.Setenv("APP_CONTACT_EMAIL", "bad value@example.org")
	if _, err = Load(); err == nil || strings.Contains(err.Error(), "bad value") {
		t.Fatalf("ошибка без значения ожидалась, получено %v", err)
	}
}

func TestMailConfig(t *testing.T) {
	base(t)
	if c, err := Load(); err != nil || c.Mail != "" {
		t.Fatalf("по умолчанию почта выключена: %q %v", c.Mail, err)
	}
	t.Setenv("APP_MAIL", "outbox")
	if _, err := Load(); err == nil {
		t.Fatal("outbox без APP_MAIL_FROM принят")
	}
	t.Setenv("APP_MAIL_FROM", "Hentaiplus <noreply@hentaiplus.example>")
	if c, err := Load(); err != nil || c.MailOutbox == "" {
		t.Fatalf("outbox в dev: %v", err)
	}
	t.Setenv("APP_ENV", "production")
	t.Setenv("APP_BASE_URL", "https://hentaiplus.example")
	if _, err := Load(); err == nil {
		t.Fatal("outbox в production принят")
	}
	t.Setenv("APP_MAIL", "smtp")
	if _, err := Load(); err == nil {
		t.Fatal("smtp без APP_SMTP_ADDR принят")
	}
	t.Setenv("APP_SMTP_ADDR", "smtp.example.com:587")
	t.Setenv("APP_SMTP_USER", "u")
	if _, err := Load(); err == nil {
		t.Fatal("APP_SMTP_USER без пароля принят")
	}
	t.Setenv("APP_SMTP_PASSWORD", "very-secret-value")
	c, err := Load()
	if err != nil || c.SMTPAddr != "smtp.example.com:587" {
		t.Fatal(err)
	}
	t.Setenv("APP_MAIL_FROM", "x\r\nBcc: a@b.c")
	if _, err := Load(); err == nil || strings.Contains(err.Error(), "very-secret-value") {
		t.Fatalf("APP_MAIL_FROM с переводом строки: %v", err)
	}
	t.Setenv("APP_MAIL", "sendmail")
	if _, err := Load(); err == nil {
		t.Fatal("неизвестный APP_MAIL принят")
	}
}

// Выключатель публикации (ADR 0020): по умолчанию включено, false — выключено, независимо от APP_PLAYBACK.
func TestPublicationSwitch(t *testing.T) {
	base(t)
	if c, err := Load(); err != nil || !c.Publication || !c.Playback {
		t.Fatalf("по умолчанию: %v %v %v", c.Publication, c.Playback, err)
	}
	t.Setenv("APP_PUBLICATION", "false")
	if c, err := Load(); err != nil || c.Publication || !c.Playback {
		t.Fatalf("false: %v %v %v", c.Publication, c.Playback, err)
	}
	t.Setenv("APP_PUBLICATION", "true")
	t.Setenv("APP_PLAYBACK", "false")
	if c, err := Load(); err != nil || !c.Publication || c.Playback {
		t.Fatalf("независимость: %v %v %v", c.Publication, c.Playback, err)
	}
}

func TestLoadGeoIPDB(t *testing.T) {
	base(t)
	if c, err := Load(); err != nil || c.GeoIPDB != "" {
		t.Fatalf("по умолчанию базы нет: %q %v", c.GeoIPDB, err)
	}
	f := filepath.Join(t.TempDir(), "country.mmdb")
	if err := os.WriteFile(f, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("APP_GEOIP_DB", f)
	if c, err := Load(); err != nil || c.GeoIPDB != f {
		t.Fatalf("база: %q %v", c.GeoIPDB, err)
	}
	for _, bad := range []string{"country.mmdb", filepath.Join(t.TempDir(), "missing.mmdb"), t.TempDir()} {
		t.Setenv("APP_GEOIP_DB", bad)
		if _, err := Load(); err == nil {
			t.Errorf("%s: принято", bad)
		}
	}
}

func TestLoadWebAuthn(t *testing.T) {
	base(t)
	if c, err := Load(); err != nil || c.WebAuthn.RPID != "" {
		t.Fatalf("по умолчанию выключено: %+v %v", c.WebAuthn, err)
	}
	t.Setenv("APP_WEBAUTHN_RP_ID", "example.com")
	if _, err := Load(); err == nil {
		t.Fatal("RP ID без Origin и без APP_ADMIN принят")
	}
	t.Setenv("APP_ADMIN", "true")
	t.Setenv("APP_DATABASE_URL", "postgres://x@localhost/x")
	t.Setenv("APP_TOTP_KEY", "MDEyMzQ1Njc4OWFiY2RlZjAxMjM0NTY3ODlhYmNkZWY=")
	if _, err := Load(); err == nil {
		t.Fatal("RP ID без Origin принят")
	}
	t.Setenv("APP_WEBAUTHN_ORIGINS", "https://example.com, https://admin.example.com")
	if c, err := Load(); err != nil || len(c.WebAuthn.Origins) != 2 {
		t.Fatalf("конфигурация: %+v %v", c.WebAuthn, err)
	}
	for _, bad := range []string{"http://example.com", "https://evil.com", "https://example.com/x"} {
		t.Setenv("APP_WEBAUTHN_ORIGINS", bad)
		if _, err := Load(); err == nil {
			t.Errorf("%s: принято", bad)
		}
	}
}

func TestLoadMetricsAddr(t *testing.T) {
	base(t)
	c, err := Load()
	if err != nil || c.MetricsAddr != "" {
		t.Fatalf("по умолчанию метрики выключены: %q %v", c.MetricsAddr, err)
	}
	for _, a := range []string{"127.0.0.1:9101", "[::1]:9101"} {
		t.Setenv("APP_METRICS_ADDR", a)
		if c, err := Load(); err != nil || c.MetricsAddr != a {
			t.Fatalf("%s: %q %v", a, c.MetricsAddr, err)
		}
	}
}

// TestLoadPasskeyRequired — APP_ADMIN_PASSKEY_REQUIRED и APP_ADMIN_FALLBACK_TTL (ADR 0027).
func TestLoadPasskeyRequired(t *testing.T) {
	base(t)
	if c, err := Load(); err != nil || c.PasskeyRequired || c.FallbackTTL != time.Hour {
		t.Fatalf("по умолчанию: %v %v %v", c.PasskeyRequired, c.FallbackTTL, err)
	}
	t.Setenv("APP_ADMIN", "true")
	t.Setenv("APP_DATABASE_URL", "postgres://x@localhost/x")
	t.Setenv("APP_TOTP_KEY", "MDEyMzQ1Njc4OWFiY2RlZjAxMjM0NTY3ODlhYmNkZWY=")
	t.Setenv("APP_ADMIN_PASSKEY_REQUIRED", "true")
	if _, err := Load(); err == nil {
		t.Fatal("обязательный ключ без APP_WEBAUTHN_* принят")
	}
	t.Setenv("APP_WEBAUTHN_RP_ID", "example.com")
	t.Setenv("APP_WEBAUTHN_ORIGINS", "https://example.com")
	if c, err := Load(); err != nil || !c.PasskeyRequired {
		t.Fatalf("включено: %v %v", c.PasskeyRequired, err)
	}
	for _, bad := range []string{"yes", "1", "TRUE"} {
		t.Setenv("APP_ADMIN_PASSKEY_REQUIRED", bad)
		if _, err := Load(); err == nil {
			t.Errorf("APP_ADMIN_PASSKEY_REQUIRED=%s принято", bad)
		}
	}
	t.Setenv("APP_ADMIN_PASSKEY_REQUIRED", "false")
	t.Setenv("APP_ADMIN_FALLBACK_TTL", "30m")
	if c, err := Load(); err != nil || c.FallbackTTL != 30*time.Minute {
		t.Fatalf("срок: %v %v", c.FallbackTTL, err)
	}
	for _, bad := range []string{"5m", "13h", "1d", "-1h", "abc"} {
		t.Setenv("APP_ADMIN_FALLBACK_TTL", bad)
		if _, err := Load(); err == nil {
			t.Errorf("APP_ADMIN_FALLBACK_TTL=%s принято", bad)
		}
	}
}

// TestLoadBackupStatusFile — APP_BACKUP_STATUS_FILE (ADR 0028): только абсолютный чистый путь.
func TestLoadBackupStatusFile(t *testing.T) {
	base(t)
	if c, err := Load(); err != nil || c.BackupStatusFile != "" {
		t.Fatalf("по умолчанию: %q %v", c.BackupStatusFile, err)
	}
	t.Setenv("APP_BACKUP_STATUS_FILE", "/var/lib/goanime/backup.prom")
	if c, err := Load(); err != nil || c.BackupStatusFile != "/var/lib/goanime/backup.prom" {
		t.Fatalf("%q %v", c.BackupStatusFile, err)
	}
	for _, bad := range []string{"backup.prom", "/var/lib/../etc/x", "/var/lib/goanime/"} {
		t.Setenv("APP_BACKUP_STATUS_FILE", bad)
		if _, err := Load(); err == nil {
			t.Errorf("%q принят", bad)
		}
	}
}

func TestBodyLimitBytes(t *testing.T) {
	cases := map[string]int64{"1": 1, "1B": 1, "1K": 1024, "1M": 1 << 20, "512K": 512 << 10, "2G": 2 << 30}
	for s, want := range cases {
		got, err := BodyLimitBytes(s)
		if err != nil || got != want {
			t.Errorf("%s: got %d %v, want %d", s, got, err, want)
		}
	}
	for _, s := range []string{"", "0", "1MB", "1.5M", "-1K"} {
		if _, err := BodyLimitBytes(s); err == nil {
			t.Errorf("%s: ожидалась ошибка", s)
		}
	}
}

func TestLoadViewKey(t *testing.T) {
	base(t)
	c, err := Load()
	if err != nil || len(c.ViewKey) != 0 {
		t.Fatalf("без ключа: %v len=%d", err, len(c.ViewKey))
	}
	t.Setenv("APP_VIEW_KEY", "c2hvcnQ=")
	if _, err := Load(); err == nil {
		t.Fatal("короткий APP_VIEW_KEY принят")
	}
	t.Setenv("APP_VIEW_KEY", "не base64!")
	if _, err := Load(); err == nil || strings.Contains(err.Error(), "не base64") {
		t.Fatalf("секрет попал в ошибку или ключ принят: %v", err)
	}
	t.Setenv("APP_VIEW_KEY", "MDEyMzQ1Njc4OWFiY2RlZjAxMjM0NTY3ODlhYmNkZWY=")
	c, err = Load()
	if err != nil || len(c.ViewKey) != 32 {
		t.Fatalf("валидный ключ: %v len=%d", err, len(c.ViewKey))
	}
}

func TestLoadAgeKey(t *testing.T) {
	base(t)
	t.Setenv("APP_AGE_KEY", "")
	if _, err := Load(); err == nil {
		t.Fatal("без APP_AGE_KEY принят")
	}
	t.Setenv("APP_AGE_KEY", "c2hvcnQ=")
	if _, err := Load(); err == nil {
		t.Fatal("короткий APP_AGE_KEY принят")
	}
	t.Setenv("APP_AGE_KEY", "не base64!")
	if _, err := Load(); err == nil || strings.Contains(err.Error(), "не base64") {
		t.Fatalf("секрет попал в ошибку или ключ принят: %v", err)
	}
	t.Setenv("APP_AGE_KEY", "MDEyMzQ1Njc4OWFiY2RlZjAxMjM0NTY3ODlhYmNkZWY=")
	c, err := Load()
	if err != nil || len(c.AgeKey) != 32 || len(c.AgeKeyPrevious) != 0 {
		t.Fatalf("валидный ключ: %v len=%d prev=%d", err, len(c.AgeKey), len(c.AgeKeyPrevious))
	}
	t.Setenv("APP_AGE_KEY_PREVIOUS", "не base64!")
	if _, err := Load(); err == nil || strings.Contains(err.Error(), "не base64") {
		t.Fatalf("предыдущий секрет попал в ошибку или ключ принят: %v", err)
	}
	t.Setenv("APP_AGE_KEY_PREVIOUS", "QUJDREVGR0hJSktMTU5PUFFSU1RVVldYWVphYmNkZWY=")
	c, err = Load()
	if err != nil || len(c.AgeKey) != 32 || len(c.AgeKeyPrevious) != 32 {
		t.Fatalf("пара ключей: %v cur=%d prev=%d", err, len(c.AgeKey), len(c.AgeKeyPrevious))
	}
}
