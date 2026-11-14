package trending

import (
	"bytes"
	"testing"
	"time"
)

func TestHashDailySalt(t *testing.T) {
	key := bytes.Repeat([]byte{0x11}, KeySize)
	d1 := time.Date(2026, 11, 14, 15, 0, 0, 0, time.UTC)
	d2 := time.Date(2026, 11, 15, 1, 0, 0, 0, time.UTC)
	a := Hash(key, d1, 7)
	b := Hash(key, d1.Add(3*time.Hour), 7) // тот же день UTC
	c := Hash(key, d2, 7)
	d := Hash(key, d1, 8)
	if len(a) != 32 {
		t.Fatalf("len=%d", len(a))
	}
	if !bytes.Equal(a, b) {
		t.Fatal("хеш должен быть одинаковым в пределах суток UTC")
	}
	if bytes.Equal(a, c) {
		t.Fatal("дневная соль должна менять хеш на следующие сутки")
	}
	if bytes.Equal(a, d) {
		t.Fatal("разные зрители не должны получать одинаковый хеш")
	}
	if Hash(nil, d1, 7) != nil || Hash(key[:8], d1, 7) != nil || Hash(key, d1, 0) != nil {
		t.Fatal("без ключа или id хеш не считается")
	}
}
