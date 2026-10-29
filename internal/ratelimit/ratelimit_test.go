package ratelimit

import (
	"fmt"
	"net/http/httptest"
	"testing"
	"time"
)

func TestBucket(t *testing.T) {
	now := time.Unix(0, 0)
	l := New(2, 3, 10, func() time.Time { return now })
	for i := range 3 {
		if ok, _ := l.Allow("a"); !ok {
			t.Fatalf("запрос %d в пределах burst отклонён", i)
		}
	}
	ok, wait := l.Allow("a")
	if ok || wait != 500*time.Millisecond {
		t.Fatalf("4-й запрос: ok=%v wait=%v", ok, wait)
	}
	if RetryAfterSeconds(wait) != "1" || RetryAfterSeconds(2100*time.Millisecond) != "3" {
		t.Fatal("Retry-After округляется вверх, минимум 1")
	}
	if ok, _ := l.Allow("b"); !ok {
		t.Fatal("другой IP — свой bucket")
	}
	now = now.Add(500 * time.Millisecond)
	if ok, _ := l.Allow("a"); !ok {
		t.Fatal("токен должен восстановиться через 1/rate")
	}
	now = now.Add(time.Hour)
	for range 3 {
		if ok, _ := l.Allow("a"); !ok {
			t.Fatal("после простоя — полный burst")
		}
	}
	if ok, _ := l.Allow("a"); ok {
		t.Fatal("burst не больше заданного")
	}
}

func TestEvictionBoundsMemory(t *testing.T) {
	now := time.Unix(0, 0)
	l := New(1, 1, 100, func() time.Time { return now })
	for i := range 10000 {
		l.Allow(fmt.Sprintf("10.0.%d.%d", i/256, i%256))
	}
	if l.Len() != 100 {
		t.Fatalf("ключей %d, предел 100", l.Len())
	}
	// LRU: недавно использованный ключ не вытесняется.
	l2 := New(1, 1, 2, func() time.Time { return now })
	l2.Allow("x")
	l2.Allow("y")
	l2.Allow("x") // x свежее y; x исчерпан
	l2.Allow("z") // вытесняет y
	if ok, _ := l2.Allow("x"); ok {
		t.Fatal("x не должен был вытесниться (иначе получил бы новый bucket)")
	}
	if l2.Len() != 2 {
		t.Fatal(l2.Len())
	}
}

func TestClientIP(t *testing.T) {
	for _, c := range []struct {
		remote, xff string
		trust       bool
		want        string
	}{
		{"203.0.113.5:1234", "", true, "203.0.113.5"},
		{"203.0.113.5:1234", "1.2.3.4", true, "203.0.113.5"},              // XFF не с loopback — игнор
		{"127.0.0.1:5555", "198.51.100.7", true, "198.51.100.7"},          // Caddy
		{"127.0.0.1:5555", "6.6.6.6, 198.51.100.7", true, "198.51.100.7"}, // подделка в начале цепочки
		{"127.0.0.1:5555", "198.51.100.7", false, "127.0.0.1"},
		{"127.0.0.1:5555", "мусор", true, "127.0.0.1"},
		{"[::1]:5555", "2001:db8:1:2:3:4:5:6", true, "2001:db8:1:2::/64"},
		{"[2001:db8::1]:80", "", true, "2001:db8::/64"},
		{"[::ffff:192.0.2.1]:80", "", true, "192.0.2.1"},
	} {
		r := httptest.NewRequest("GET", "/", nil)
		r.RemoteAddr = c.remote
		if c.xff != "" {
			r.Header.Set("X-Forwarded-For", c.xff)
		}
		if got := ClientIP(r, c.trust); got != c.want {
			t.Errorf("%s xff=%q trust=%v: %q, want %q", c.remote, c.xff, c.trust, got, c.want)
		}
	}
}
