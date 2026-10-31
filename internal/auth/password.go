// Package auth — вход администратора (L2, этап 1; docs/adr/0005-admin-auth.md):
// Argon2id, серверные сессии с хешированным токеном, ограничение частоты входа в PostgreSQL.
package auth

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"

	"golang.org/x/crypto/argon2"
)

// Параметры Argon2id (OWASP: m ≥ 19 MiB, t ≥ 2). 64 MiB × 2 прохода, 1 поток — сервер 1 CPU / 2 ГБ.
const (
	argonMemory  = 64 * 1024 // KiB
	argonTime    = 2
	argonThreads = 1
	argonKeyLen  = 32
	saltLen      = 16
	// MinPasswordLen / MaxPasswordLen — границы пароля (верхняя — от DoS хешированием).
	MinPasswordLen = 12
	MaxPasswordLen = 256
)

// hashSlots ограничивает одновременные вычисления Argon2id (64 MiB каждое).
var hashSlots = make(chan struct{}, 2)

var errBadHash = errors.New("auth: неверный формат хеша")

// HashPassword возвращает PHC-строку $argon2id$v=19$m=…,t=…,p=…$соль$хеш.
func HashPassword(pw string) (string, error) {
	if len(pw) < MinPasswordLen || len(pw) > MaxPasswordLen {
		return "", fmt.Errorf("auth: длина пароля должна быть %d–%d байт", MinPasswordLen, MaxPasswordLen)
	}
	salt := make([]byte, saltLen)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	key := derive(pw, salt, argonTime, argonMemory, argonThreads, argonKeyLen)
	b := base64.RawStdEncoding
	return fmt.Sprintf("$argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s", argon2.Version, argonMemory, argonTime, argonThreads, b.EncodeToString(salt), b.EncodeToString(key)), nil
}

func derive(pw string, salt []byte, t, m uint32, p uint8, n uint32) []byte {
	hashSlots <- struct{}{}
	defer func() { <-hashSlots }()
	return argon2.IDKey([]byte(pw), salt, t, m, p, n)
}

// VerifyPassword сравнивает пароль с PHC-строкой за постоянное время.
func VerifyPassword(pw, encoded string) (bool, error) {
	parts := strings.Split(encoded, "$")
	if len(parts) != 6 || parts[0] != "" || parts[1] != "argon2id" {
		return false, errBadHash
	}
	var v int
	if _, err := fmt.Sscanf(parts[2], "v=%d", &v); err != nil || v != argon2.Version {
		return false, errBadHash
	}
	var m, t uint32
	var p uint8
	if _, err := fmt.Sscanf(parts[3], "m=%d,t=%d,p=%d", &m, &t, &p); err != nil || m < 8*1024 || m > 256*1024 || t < 1 || t > 10 || p < 1 || p > 8 {
		return false, errBadHash
	}
	b := base64.RawStdEncoding
	salt, err := b.DecodeString(parts[4])
	if err != nil || len(salt) < 8 {
		return false, errBadHash
	}
	want, err := b.DecodeString(parts[5])
	if err != nil || len(want) < 16 || len(want) > 64 {
		return false, errBadHash
	}
	if len(pw) > MaxPasswordLen {
		pw = pw[:MaxPasswordLen] // время то же, но такой пароль заведомо не совпадёт с созданным HashPassword
		want = append([]byte{}, want...)
		want[0] ^= 0xff
	}
	got := derive(pw, salt, t, m, p, uint32(len(want)))
	return subtle.ConstantTimeCompare(got, want) == 1, nil
}

// dummyHash — хеш случайного пароля: для неизвестного имени выполняется та же работа,
// что и для существующего (время ответа не выдаёт наличие учётной записи).
var dummyHash = func() string {
	r := make([]byte, 24)
	_, _ = rand.Read(r)
	h, err := HashPassword(base64.RawStdEncoding.EncodeToString(r))
	if err != nil {
		panic(err)
	}
	return h
}()
