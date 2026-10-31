package auth

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1" //nolint:gosec // RFC 6238 / совместимость с приложениями-аутентификаторами: HMAC-SHA1
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base32"
	"encoding/binary"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// TOTP по RFC 6238: HMAC-SHA1, 6 цифр, шаг 30 с, допуск ±1 шаг.
const (
	totpPeriod  = 30
	totpDigits  = 6
	totpSkew    = 1
	secretLen   = 20 // 160 бит (RFC 4226 рекомендует ≥ 128)
	recoveryN   = 10
	recoveryLen = 16 // символов base32 → 80 бит
	// Issuer — имя в приложении-аутентификаторе.
	Issuer = "Hentaiplus"
)

var b32 = base32.StdEncoding.WithPadding(base32.NoPadding)

// TOTPStep — номер 30-секундного шага для момента t.
func TOTPStep(t time.Time) int64 { return t.Unix() / totpPeriod }

// TOTPCode — код для шага (RFC 4226, динамическое усечение).
func TOTPCode(secret []byte, step int64) string {
	var msg [8]byte
	binary.BigEndian.PutUint64(msg[:], uint64(step))
	m := hmac.New(sha1.New, secret)
	m.Write(msg[:])
	h := m.Sum(nil)
	off := h[len(h)-1] & 0x0f
	v := binary.BigEndian.Uint32(h[off:off+4]) & 0x7fffffff
	return fmt.Sprintf("%0*d", totpDigits, v%1_000_000)
}

// matchTOTP — шаг, которому соответствует код (t-1, t, t+1), или -1. Сравнение за постоянное время.
func matchTOTP(secret []byte, code string, now time.Time) int64 {
	if len(code) != totpDigits {
		return -1
	}
	if _, err := strconv.Atoi(code); err != nil {
		return -1
	}
	cur := TOTPStep(now)
	found := int64(-1)
	for d := int64(-totpSkew); d <= totpSkew; d++ {
		if subtle.ConstantTimeCompare([]byte(TOTPCode(secret, cur+d)), []byte(code)) == 1 && found < 0 {
			found = cur + d
		}
	}
	return found
}

// NormalizeCode убирает пробелы и дефисы, приводит к верхнему регистру.
func NormalizeCode(s string) string {
	return strings.ToUpper(strings.NewReplacer(" ", "", "-", "", "\t", "").Replace(strings.TrimSpace(s)))
}

// OTPAuthURI — ссылка для QR (otpauth://totp/Issuer:имя?secret=…).
func OTPAuthURI(username string, secret []byte) string {
	v := url.Values{}
	v.Set("secret", b32.EncodeToString(secret))
	v.Set("issuer", Issuer)
	v.Set("algorithm", "SHA1")
	v.Set("digits", strconv.Itoa(totpDigits))
	v.Set("period", strconv.Itoa(totpPeriod))
	return "otpauth://totp/" + url.PathEscape(Issuer+":"+username) + "?" + v.Encode()
}

// FormatSecret — секрет base32 группами по 4 для ручного ввода.
func FormatSecret(secret []byte) string {
	s := b32.EncodeToString(secret)
	var parts []string
	for i := 0; i < len(s); i += 4 {
		parts = append(parts, s[i:min(i+4, len(s))])
	}
	return strings.Join(parts, " ")
}

// newRecoveryCodes — коды восстановления (показываются один раз) и их sha256.
func newRecoveryCodes() ([]string, [][]byte, error) {
	codes := make([]string, recoveryN)
	hashes := make([][]byte, recoveryN)
	for i := range codes {
		b := make([]byte, 10)
		if _, err := rand.Read(b); err != nil {
			return nil, nil, err
		}
		s := b32.EncodeToString(b)[:recoveryLen]
		codes[i] = s[0:4] + "-" + s[4:8] + "-" + s[8:12] + "-" + s[12:16]
		hashes[i] = RecoveryHash(s)
	}
	return codes, hashes, nil
}

// RecoveryHash — sha256 нормализованного кода восстановления.
func RecoveryHash(normalized string) []byte {
	h := sha256.Sum256([]byte("hp-recovery:v1:" + normalized))
	return h[:]
}

func looksLikeRecovery(n string) bool {
	if len(n) != recoveryLen {
		return false
	}
	_, err := b32.DecodeString(n + strings.Repeat("A", (8-len(n)%8)%8))
	return err == nil
}

// Box — AES-256-GCM для секретов TOTP; ключ — APP_TOTP_KEY (32 байта), вне БД и бэкапов.
type Box struct{ aead cipher.AEAD }

// NewBox создаёт шифратор из 32-байтного ключа.
func NewBox(key []byte) (*Box, error) {
	if len(key) != 32 {
		return nil, errors.New("auth: ключ TOTP должен быть 32 байта")
	}
	b, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	g, err := cipher.NewGCM(b)
	if err != nil {
		return nil, err
	}
	return &Box{aead: g}, nil
}

func aad(userID int64) []byte { return []byte("hp-admin-totp:v1:" + strconv.FormatInt(userID, 10)) }

// Seal шифрует секрет; результат nonce||ciphertext, привязан к учётке (AAD).
func (b *Box) Seal(userID int64, secret []byte) ([]byte, error) {
	nonce := make([]byte, b.aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return nil, err
	}
	return b.aead.Seal(nonce, nonce, secret, aad(userID)), nil
}

// Open расшифровывает результат Seal.
func (b *Box) Open(userID int64, sealed []byte) ([]byte, error) {
	n := b.aead.NonceSize()
	if len(sealed) < n+b.aead.Overhead() {
		return nil, errors.New("auth: повреждённый секрет TOTP")
	}
	return b.aead.Open(nil, sealed[:n], sealed[n:], aad(userID))
}
