// Package config loads application settings from environment variables.
package config

import (
	"encoding/base64"
	"fmt"
	"net"
	netmail "net/mail"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"goanime/internal/auth"
)

// Config holds runtime settings. Secrets are never logged.
type Config struct {
	Env             string
	Addr            string
	DatabaseURL     string
	ReadTimeout     time.Duration
	WriteTimeout    time.Duration
	IdleTimeout     time.Duration
	ShutdownTimeout time.Duration
	// MetricsAddr — отдельный listener /metrics (APP_METRICS_ADDR, ADR 0024): только loopback IP:порт; пусто — метрики выключены.
	MetricsAddr string
	// BackupStatusFile — файл состояния scripts/backup.sh для метрик бэкапа (APP_BACKUP_STATUS_FILE,
	// ADR 0028): абсолютный путь; пусто — метрики бэкапа не публикуются.
	BackupStatusFile string
	BodyLimit        string
	FlagsPath        string
	StaticDir        string
	// PostersDir — каталог постеров <slug>.webp (APP_POSTERS_DIR, необязательно; отдаёт приложение по /media/posters/ за ageGate).
	PostersDir string
	// PosterUploadDir — каталог постеров, загружаемых в админке (APP_POSTER_UPLOAD_DIR; вне web root, запись — только приложение; ADR 0008).
	PosterUploadDir string
	// AvatarUploadDir — каталог аватаров зрителей (APP_AVATAR_UPLOAD_DIR; вне web root, запись — только приложение; ADR 0054).
	// FrameUploadDir — каталог кадров тайтла (APP_FRAME_UPLOAD_DIR; вне web root, запись — только приложение; ADR 0073).
	AvatarUploadDir string
	FrameUploadDir  string
	// BaseURL — внешний адрес сайта для robots.txt и sitemap.xml (без завершающего /).
	BaseURL string
	// HLSDir — каталог готового HLS (APP_HLS_DIR; по умолчанию <APP_MEDIA_DIR>/hls), только чтение; ADR 0013.
	HLSDir string
	// Playback — просмотр видео (APP_PLAYBACK, по умолчанию true; false — выключатель, ADR 0013).
	Playback bool
	// Publication — публикация тайтлов и эпизодов в админке (APP_PUBLICATION, по умолчанию true;
	// false — выключатель: перевод в published запрещён, снятие/удаление/отзыв работают; ADR 0020).
	// Независим от Playback: выключенный просмотр не мешает публиковать карточки, и наоборот.
	Publication bool
	// GeoIPDB — локальная база стран MMDB (APP_GEOIP_DB, абсолютный путь; ADR 0022). Пусто — базы нет:
	// страна зрителя всегда неизвестна, смотреть можно только материал с правами WW. Указанный, но
	// отсутствующий или испорченный файл — ошибка старта (не тихий обход).
	GeoIPDB string
	// HSTS — выдавать Strict-Transport-Security; только за HTTPS-прокси (Caddy).
	HSTS bool
	// Admin — вход администратора /login, /logout, /admin (APP_ADMIN=true; L2 этап 1, ADR 0005). По умолчанию выключен.
	Admin bool
	// WebAuthn — ключи доступа администратора (ADR 0023): APP_WEBAUTHN_RP_ID и APP_WEBAUTHN_ORIGINS
	// (через запятую, точные схема://хост[:порт]). Обе пусты — ключи выключены, вход по TOTP.
	// Задана одна или значение неверно — ошибка старта.
	WebAuthn auth.PasskeyConfig
	// PasskeyRequired — APP_ADMIN_PASSKEY_REQUIRED=true (ADR 0027; по умолчанию false): учётка персонала с ключом
	// входит только ключом, без ключа — по коду с коротким сроком FallbackTTL (APP_ADMIN_FALLBACK_TTL, 10m–12h,
	// по умолчанию 1h) и пометкой totp_fallback. Требует APP_WEBAUTHN_*.
	PasskeyRequired bool
	FallbackTTL     time.Duration
	// TOTPKey — ключ AES-256 для секретов TOTP (APP_TOTP_KEY, base64 32 байта); обязателен при APP_ADMIN=true.
	TOTPKey []byte
	// ViewKey — HMAC для хеша зрителя в журнале просмотров (APP_VIEW_KEY, base64 32 байта, ADR 0040).
	// Не обязателен: пусто или не задан — просмотры не записываются, блок «В тренде» идёт в запасной список.
	ViewKey []byte
	// AgeKey — HMAC-SHA256 для cookie возрастного барьера (APP_AGE_KEY, base64 32 байта, ADR 0084). Обязателен.
	// AgeKeyPrevious — необязательный предыдущий ключ при ротации (APP_AGE_KEY_PREVIOUS).
	AgeKey         []byte
	AgeKeyPrevious []byte
	// Лимит частоты списков (/catalog, /search, жанр, год) на IP: RateRPS в среднем, RateBurst запас,
	// RateMaxClients — предел числа отслеживаемых IP (память). RateRPS=0 — лимит выключен.
	RateRPS        float64
	RateBurst      int
	RateMaxClients int
	// RateNewBurst — запас нового/вытесненного из LRU IP (меньше RateBurst: вытеснение не даёт полный burst).
	RateNewBurst int
	// Агрегатный bucket на подсеть (/24 IPv4, /64 IPv6): RateSubnetRPS = 5×RateRPS, запас RateSubnetBurst.
	RateSubnetBurst int
	RateSubnetRPS   float64
	// TrustLoopbackProxy — IP из X-Forwarded-For только для соединений с loopback (Caddy).
	TrustLoopbackProxy bool
	// QueryTimeout — предел на данные страницы; SlowQuery — порог лога медленных SQL.
	QueryTimeout time.Duration
	SlowQuery    time.Duration
	// FacetTTL — кэш фильтров каталога (жанры/годы со счётчиками).
	FacetTTL time.Duration
	// ContactEmail — контакт владельца на /help, /privacy, /terms (APP_CONTACT_EMAIL, необязательно;
	// пусто — строка контакта не выводится). Приёмка L1 требует его до публичного запуска.
	ContactEmail string
	// Почта для приглашений, подтверждения email и сброса пароля (ADR 0014/0018): APP_MAIL = "" (выключена) | smtp | outbox
	// (только dev: письма файлами в APP_MAIL_OUTBOX). APP_MAIL_FROM — адрес отправителя.
	Mail         string
	MailFrom     string
	MailOutbox   string
	SMTPAddr     string
	SMTPUser     string
	SMTPPassword string
	// Лимит запросов HLS на учётку и на IP (APP_HLS_RPS, APP_HLS_BURST; ADR 0014).
	HLSRPS   float64
	HLSBurst int
}

// Envs — допустимые значения APP_ENV.
var Envs = map[string]bool{"dev": true, "staging": true, "production": true}

// contactEmailRe — адрес владельца без имени, комментариев и кавычек: выводится в mailto: ссылке.
var contactEmailRe = regexp.MustCompile(`^[A-Za-z0-9._%+-]{1,64}@[A-Za-z0-9-]{1,63}(\.[A-Za-z0-9-]{1,63})+$`)

// bodyLimitRe совпадает с форматом BodyLimit Echo v4 (например 1M, 512K); v5 принимает байты.
var bodyLimitRe = regexp.MustCompile(`^[1-9][0-9]*[BKMGTP]?$`)

// BodyLimitBytes переводит APP_BODY_LIMIT в байты (суффиксы как у Echo v4 / gommon: 1K=1024).
func BodyLimitBytes(s string) (int64, error) {
	if !bodyLimitRe.MatchString(s) {
		return 0, fmt.Errorf("config: APP_BODY_LIMIT %q: ожидается число с суффиксом B/K/M/G/T/P", s)
	}
	mult := int64(1)
	switch s[len(s)-1] {
	case 'K':
		mult = 1 << 10
		s = s[:len(s)-1]
	case 'M':
		mult = 1 << 20
		s = s[:len(s)-1]
	case 'G':
		mult = 1 << 30
		s = s[:len(s)-1]
	case 'T':
		mult = 1 << 40
		s = s[:len(s)-1]
	case 'P':
		mult = 1 << 50
		s = s[:len(s)-1]
	case 'B':
		s = s[:len(s)-1]
	}
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil {
		return 0, err
	}
	return n * mult, nil
}

// Load reads configuration from the environment and validates it.
func Load() (Config, error) {
	c := Config{
		Env:             os.Getenv("APP_ENV"),
		Addr:            getenv("APP_ADDR", "127.0.0.1:8081"),
		DatabaseURL:     os.Getenv("APP_DATABASE_URL"),
		BodyLimit:       getenv("APP_BODY_LIMIT", "1M"),
		FlagsPath:       getenv("APP_FLAGS", "config/flags.yaml"),
		StaticDir:       getenv("APP_STATIC_DIR", "web/static"),
		PostersDir:      os.Getenv("APP_POSTERS_DIR"),
		PosterUploadDir: os.Getenv("APP_POSTER_UPLOAD_DIR"),
		AvatarUploadDir: os.Getenv("APP_AVATAR_UPLOAD_DIR"),
		FrameUploadDir:  os.Getenv("APP_FRAME_UPLOAD_DIR"),
		BaseURL:         strings.TrimRight(getenv("APP_BASE_URL", "http://127.0.0.1:8081"), "/"),
		HSTS:            os.Getenv("APP_HSTS") == "true",
		HLSDir:          os.Getenv("APP_HLS_DIR"),
		Playback:        true,
		Publication:     true,
		ContactEmail:    strings.TrimSpace(os.Getenv("APP_CONTACT_EMAIL")),
	}
	if c.MetricsAddr = os.Getenv("APP_METRICS_ADDR"); c.MetricsAddr != "" {
		if err := checkMetricsAddr(c.MetricsAddr, c.Addr); err != nil {
			return c, err
		}
	}
	if c.BackupStatusFile = os.Getenv("APP_BACKUP_STATUS_FILE"); c.BackupStatusFile != "" {
		if !filepath.IsAbs(c.BackupStatusFile) || filepath.Clean(c.BackupStatusFile) != c.BackupStatusFile {
			return c, fmt.Errorf("config: APP_BACKUP_STATUS_FILE — нужен абсолютный путь в каноническом виде (без ./, ../ и / в конце)")
		}
	}
	if !Envs[c.Env] {
		return c, fmt.Errorf("config: APP_ENV должен быть dev, staging или production, получено %q", c.Env)
	}
	if _, err := BodyLimitBytes(c.BodyLimit); err != nil {
		return c, err
	}
	for _, d := range []struct {
		k   string
		def time.Duration
		dst *time.Duration
	}{
		{"APP_READ_TIMEOUT", 10 * time.Second, &c.ReadTimeout},
		{"APP_WRITE_TIMEOUT", 15 * time.Second, &c.WriteTimeout},
		{"APP_IDLE_TIMEOUT", 60 * time.Second, &c.IdleTimeout},
		{"APP_SHUTDOWN_TIMEOUT", 10 * time.Second, &c.ShutdownTimeout},
		{"APP_QUERY_TIMEOUT", 3 * time.Second, &c.QueryTimeout},
		{"APP_SLOW_QUERY", 200 * time.Millisecond, &c.SlowQuery},
		{"APP_FACET_TTL", 60 * time.Second, &c.FacetTTL},
	} {
		v, err := dur(d.k, d.def)
		if err != nil {
			return c, err
		}
		*d.dst = v
	}
	if u, err := url.Parse(c.BaseURL); err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.Path != "" {
		return c, fmt.Errorf("config: APP_BASE_URL %q: ожидается http(s)://хост[:порт] без пути", c.BaseURL)
	}
	if c.Env == "production" && !strings.HasPrefix(c.BaseURL, "https://") {
		return c, fmt.Errorf("config: в production APP_BASE_URL должен быть https://")
	}
	if c.HSTS && !strings.HasPrefix(c.BaseURL, "https://") {
		return c, fmt.Errorf("config: APP_HSTS=true требует https:// в APP_BASE_URL")
	}
	if c.ContactEmail != "" && (len(c.ContactEmail) > 254 || !contactEmailRe.MatchString(c.ContactEmail)) {
		return c, fmt.Errorf("config: APP_CONTACT_EMAIL: ожидается адрес вида имя@домен") // значение не печатаем
	}
	if c.HLSDir == "" && os.Getenv("APP_MEDIA_DIR") != "" {
		c.HLSDir = filepath.Join(os.Getenv("APP_MEDIA_DIR"), "hls")
	}
	if c.GeoIPDB = os.Getenv("APP_GEOIP_DB"); c.GeoIPDB != "" {
		if !filepath.IsAbs(c.GeoIPDB) {
			return c, fmt.Errorf("config: APP_GEOIP_DB — абсолютный путь к файлу .mmdb")
		}
		if st, err := os.Stat(c.GeoIPDB); err != nil || !st.Mode().IsRegular() {
			return c, fmt.Errorf("config: APP_GEOIP_DB: файл базы недоступен")
		}
	}
	switch os.Getenv("APP_PLAYBACK") {
	case "", "true":
	case "false":
		c.Playback = false
	default:
		return c, fmt.Errorf("config: APP_PLAYBACK — true или false")
	}
	switch os.Getenv("APP_PUBLICATION") {
	case "", "true":
	case "false":
		c.Publication = false
	default:
		return c, fmt.Errorf("config: APP_PUBLICATION — true или false")
	}
	switch v := os.Getenv("APP_ADMIN"); v {
	case "", "false":
	case "true":
		c.Admin = true
		if c.DatabaseURL == "" {
			return c, fmt.Errorf("config: APP_ADMIN=true требует APP_DATABASE_URL")
		}
		k, err := base64.StdEncoding.DecodeString(os.Getenv("APP_TOTP_KEY"))
		if err != nil || len(k) != 32 {
			return c, fmt.Errorf("config: APP_ADMIN=true требует APP_TOTP_KEY — base64 от 32 случайных байт (openssl rand -base64 32)") // значение не печатаем
		}
		c.TOTPKey = k
	default:
		return c, fmt.Errorf("config: APP_ADMIN %q: ожидается true или false", v)
	}
	if v := strings.TrimSpace(os.Getenv("APP_VIEW_KEY")); v != "" {
		k, err := base64.StdEncoding.DecodeString(v)
		if err != nil || len(k) != 32 {
			return c, fmt.Errorf("config: APP_VIEW_KEY должен быть base64 от 32 случайных байт (openssl rand -base64 32)") // значение не печатаем
		}
		c.ViewKey = k
	}
	ak, akErr := decodeSecret32("APP_AGE_KEY", strings.TrimSpace(os.Getenv("APP_AGE_KEY")), true)
	if akErr != nil {
		return c, akErr
	}
	c.AgeKey = ak
	if v := strings.TrimSpace(os.Getenv("APP_AGE_KEY_PREVIOUS")); v != "" {
		pk, prevErr := decodeSecret32("APP_AGE_KEY_PREVIOUS", v, true)
		if prevErr != nil {
			return c, prevErr
		}
		c.AgeKeyPrevious = pk
	}
	rp, origins := strings.TrimSpace(os.Getenv("APP_WEBAUTHN_RP_ID")), strings.TrimSpace(os.Getenv("APP_WEBAUTHN_ORIGINS"))
	if rp != "" || origins != "" {
		if !c.Admin {
			return c, fmt.Errorf("config: APP_WEBAUTHN_* требует APP_ADMIN=true")
		}
		c.WebAuthn = auth.PasskeyConfig{RPID: rp, Dev: c.Env == "dev"}
		for _, o := range strings.Split(origins, ",") {
			if o = strings.TrimSpace(o); o != "" {
				c.WebAuthn.Origins = append(c.WebAuthn.Origins, o)
			}
		}
		if err := c.WebAuthn.Validate(); err != nil {
			return c, fmt.Errorf("config: %w", err)
		}
	}
	switch v := os.Getenv("APP_ADMIN_PASSKEY_REQUIRED"); v {
	case "", "false":
	case "true":
		if c.WebAuthn.RPID == "" {
			return c, fmt.Errorf("config: APP_ADMIN_PASSKEY_REQUIRED=true требует APP_WEBAUTHN_RP_ID и APP_WEBAUTHN_ORIGINS")
		}
		c.PasskeyRequired = true
	default:
		return c, fmt.Errorf("config: APP_ADMIN_PASSKEY_REQUIRED %q: ожидается true или false", v)
	}
	if v := os.Getenv("APP_ADMIN_FALLBACK_TTL"); v != "" {
		d, err := time.ParseDuration(v)
		if err != nil || d < 10*time.Minute || d > 12*time.Hour {
			return c, fmt.Errorf("config: APP_ADMIN_FALLBACK_TTL: длительность от 10m до 12h")
		}
		c.FallbackTTL = d
	} else {
		c.FallbackTTL = time.Hour
	}
	if err := c.loadMail(); err != nil {
		return c, err
	}
	c.TrustLoopbackProxy = getenv("APP_TRUST_LOOPBACK_PROXY", "true") == "true"
	var err error
	if c.RateRPS, err = strconv.ParseFloat(getenv("APP_RATE_RPS", "2"), 64); err != nil || c.RateRPS < 0 || c.RateRPS > 1000 {
		return c, fmt.Errorf("config: APP_RATE_RPS: число 0–1000")
	}
	for _, n := range []struct {
		k        string
		def, max int
		dst      *int
	}{{"APP_RATE_BURST", 20, 10000, &c.RateBurst}, {"APP_RATE_MAX_CLIENTS", 10000, 1000000, &c.RateMaxClients},
		{"APP_RATE_NEW_BURST", 5, 10000, &c.RateNewBurst}, {"APP_RATE_SUBNET_BURST", 60, 100000, &c.RateSubnetBurst}} {
		v, e := strconv.Atoi(getenv(n.k, strconv.Itoa(n.def)))
		if e != nil || v < 1 || v > n.max {
			return c, fmt.Errorf("config: %s: целое 1–%d", n.k, n.max)
		}
		*n.dst = v
	}
	if c.HLSRPS, err = strconv.ParseFloat(getenv("APP_HLS_RPS", "15"), 64); err != nil || c.HLSRPS <= 0 || c.HLSRPS > 1000 {
		return c, fmt.Errorf("config: APP_HLS_RPS: число больше 0 и не больше 1000")
	}
	if c.HLSBurst, err = strconv.Atoi(getenv("APP_HLS_BURST", "200")); err != nil || c.HLSBurst < 1 || c.HLSBurst > 100000 {
		return c, fmt.Errorf("config: APP_HLS_BURST: целое 1–100000")
	}
	c.RateNewBurst = min(c.RateNewBurst, c.RateBurst)
	c.RateSubnetRPS = 5 * c.RateRPS
	st, err := os.Stat(c.StaticDir)
	if err != nil || !st.IsDir() {
		return c, fmt.Errorf("config: APP_STATIC_DIR %q не найден или не каталог", c.StaticDir)
	}
	return c, nil
}

// ReadHeaderTimeout — короче ReadTimeout (защита от медленных заголовков).
func (c Config) ReadHeaderTimeout() time.Duration {
	if c.ReadTimeout < 5*time.Second {
		return c.ReadTimeout
	}
	return 5 * time.Second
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
	if d <= 0 {
		return 0, fmt.Errorf("config: %s должен быть > 0", k)
	}
	return d, nil
}

// loadMail — настройки почты. Пароль SMTP и адреса в ошибках не печатаются.
func (c *Config) loadMail() error {
	c.Mail = os.Getenv("APP_MAIL")
	switch c.Mail {
	case "":
		return nil
	case "smtp", "outbox":
	default:
		return fmt.Errorf("config: APP_MAIL — пусто, smtp или outbox")
	}
	if c.Mail == "outbox" && c.Env != "dev" {
		return fmt.Errorf("config: APP_MAIL=outbox допустим только при APP_ENV=dev")
	}
	c.MailFrom = strings.TrimSpace(os.Getenv("APP_MAIL_FROM"))
	if a, err := netmail.ParseAddress(c.MailFrom); err != nil || strings.ContainsAny(c.MailFrom, "\r\n") || !contactEmailRe.MatchString(a.Address) {
		return fmt.Errorf("config: APP_MAIL_FROM: ожидается адрес отправителя, например «Hentaiplus <noreply@домен>»")
	}
	if c.Mail == "outbox" {
		c.MailOutbox = getenv("APP_MAIL_OUTBOX", "tmp/mail-outbox")
		return nil
	}
	c.SMTPAddr = os.Getenv("APP_SMTP_ADDR")
	if h, p, err := net.SplitHostPort(c.SMTPAddr); err != nil || h == "" || p == "" {
		return fmt.Errorf("config: APP_SMTP_ADDR: ожидается хост:порт (587 — STARTTLS, 465 — TLS)")
	}
	c.SMTPUser = os.Getenv("APP_SMTP_USER")
	c.SMTPPassword = os.Getenv("APP_SMTP_PASSWORD")
	if (c.SMTPUser == "") != (c.SMTPPassword == "") {
		return fmt.Errorf("config: APP_SMTP_USER и APP_SMTP_PASSWORD задаются вместе")
	}
	return nil
}

// MailConfig — настройки для mail.New.
func (c Config) MailConfig() (kind, from, outbox, addr, user, password string) {
	return c.Mail, c.MailFrom, c.MailOutbox, c.SMTPAddr, c.SMTPUser, c.SMTPPassword
}

// checkMetricsAddr: метрики не публикуются наружу — только литеральный loopback IP с портом,
// не совпадающий с публичным адресом приложения (имена хостов не принимаются: их разрешение не проверить).
func checkMetricsAddr(addr, appAddr string) error {
	h, p, err := net.SplitHostPort(addr)
	ip := net.ParseIP(h)
	if err != nil || ip == nil || !ip.IsLoopback() || p == "" || p == "0" {
		return fmt.Errorf("config: APP_METRICS_ADDR %q: ожидается loopback IP:порт, например 127.0.0.1:9101", addr)
	}
	if addr == appAddr {
		return fmt.Errorf("config: APP_METRICS_ADDR совпадает с APP_ADDR")
	}
	return nil
}

// decodeSecret32 разбирает base64 от ровно 32 байт. Значение в ошибку не входит.
func decodeSecret32(name, v string, required bool) ([]byte, error) {
	if v == "" {
		if required {
			return nil, fmt.Errorf("config: %s обязателен — base64 от 32 случайных байт (openssl rand -base64 32)", name)
		}
		return nil, nil
	}
	k, err := base64.StdEncoding.DecodeString(v)
	if err != nil || len(k) != 32 {
		return nil, fmt.Errorf("config: %s должен быть base64 от 32 случайных байт (openssl rand -base64 32)", name)
	}
	return k, nil
}
