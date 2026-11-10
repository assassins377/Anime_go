// Package webauthntest — программный аутентификатор для тестов (ADR 0023): собирает ответы
// navigator.credentials.create/get по спецификации WebAuthn (attestation "none", ES256) и подписывает
// их ключом crypto/ecdsa. Это НЕ проверка в браузере и НЕ физический ключ: он проверяет серверную
// сторону (библиотеку go-webauthn и привязку вызовов), а не поведение браузеров и устройств.
// Только для тестов; рантайм пакет не импортирует.
package webauthntest

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"

	"github.com/fxamacker/cbor/v2"
)

// Flags — биты authenticatorData.
const (
	UP = 0x01
	UV = 0x04
	BE = 0x08
	BS = 0x10
	AT = 0x40
)

var b64 = base64.RawURLEncoding

// Authenticator — один ключ (credential) с собственной парой ключей.
type Authenticator struct {
	ID      []byte
	Key     *ecdsa.PrivateKey
	Counter uint32
	Flags   byte // по умолчанию UP|UV
	Handle  []byte
}

// New — новый ключ со случайным credential ID.
func New() *Authenticator {
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		panic(err)
	}
	id := make([]byte, 32)
	_, _ = rand.Read(id)
	return &Authenticator{ID: id, Key: k, Flags: UP | UV}
}

// Options — то, что тесту нужно из JSON параметров сервера.
type Options struct {
	PublicKey struct {
		Challenge string `json:"challenge"`
		RPID      string `json:"rpId"`
		RP        struct {
			ID string `json:"id"`
		} `json:"rp"`
		User struct {
			ID string `json:"id"`
		} `json:"user"`
	} `json:"publicKey"`
}

// ParseOptions разбирает ответ сервера (CredentialCreation/CredentialAssertion).
func ParseOptions(b []byte) (Options, error) {
	var o Options
	err := json.Unmarshal(b, &o)
	return o, err
}

func clientData(typ, challenge, origin string) []byte {
	b, _ := json.Marshal(map[string]any{"type": typ, "challenge": challenge, "origin": origin, "crossOrigin": false})
	return b
}

func (a *Authenticator) authData(rpID string, flags byte, attested bool) []byte {
	h := sha256.Sum256([]byte(rpID))
	out := append([]byte{}, h[:]...)
	out = append(out, flags)
	out = binary.BigEndian.AppendUint32(out, a.Counter)
	if attested {
		out = append(out, make([]byte, 16)...) // AAGUID нулевой (как у attestation none)
		out = binary.BigEndian.AppendUint16(out, uint16(len(a.ID)))
		out = append(out, a.ID...)
		x, y := a.Key.X.FillBytes(make([]byte, 32)), a.Key.Y.FillBytes(make([]byte, 32))
		ck, _ := cbor.Marshal(map[int]any{1: 2, 3: -7, -1: 1, -2: x, -3: y})
		out = append(out, ck...)
	}
	return out
}

// Create — ответ на регистрацию для данного RP ID и Origin (challenge — из параметров сервера).
func (a *Authenticator) Create(challenge, rpID, origin string) []byte {
	cd := clientData("webauthn.create", challenge, origin)
	ao, _ := cbor.Marshal(map[string]any{"fmt": "none", "attStmt": map[string]any{}, "authData": a.authData(rpID, a.Flags|AT, true)})
	b, _ := json.Marshal(map[string]any{"id": b64.EncodeToString(a.ID), "rawId": b64.EncodeToString(a.ID), "type": "public-key",
		"response":               map[string]any{"clientDataJSON": b64.EncodeToString(cd), "attestationObject": b64.EncodeToString(ao), "transports": []string{"internal"}},
		"clientExtensionResults": map[string]any{}})
	return b
}

// Get — подписанный ответ на вход. Counter увеличивается, только если он не нулевой (синхронизируемые
// passkey всегда шлют 0).
func (a *Authenticator) Get(challenge, rpID, origin string) []byte {
	if a.Counter != 0 {
		a.Counter++
	}
	return a.GetRaw(challenge, rpID, origin, a.Flags, nil)
}

// GetRaw — ответ с заданными флагами; tamper (если не nil) портит подписываемые данные после подписи.
func (a *Authenticator) GetRaw(challenge, rpID, origin string, flags byte, tamper func(ad, cd []byte)) []byte {
	cd := clientData("webauthn.get", challenge, origin)
	ad := a.authData(rpID, flags, false)
	h := sha256.Sum256(cd)
	sum := sha256.Sum256(append(append([]byte{}, ad...), h[:]...))
	sig, err := ecdsa.SignASN1(rand.Reader, a.Key, sum[:])
	if err != nil {
		panic(err)
	}
	if tamper != nil {
		tamper(ad, cd)
	}
	resp := map[string]any{"clientDataJSON": b64.EncodeToString(cd), "authenticatorData": b64.EncodeToString(ad), "signature": b64.EncodeToString(sig)}
	if a.Handle != nil {
		resp["userHandle"] = b64.EncodeToString(a.Handle)
	}
	b, _ := json.Marshal(map[string]any{"id": b64.EncodeToString(a.ID), "rawId": b64.EncodeToString(a.ID), "type": "public-key",
		"response": resp, "clientExtensionResults": map[string]any{}})
	return b
}
