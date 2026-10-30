package ratelimit

import (
	"fmt"
	"net/http/httptest"
	"sync"
	"sync/atomic"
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
		{"[::1]:5555", "2001:db8:1:2:3:4:5:6", true, "2001:db8:1:2:3:4:5:6"},
		{"[2001:db8::1]:80", "", true, "2001:db8::1"},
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

func TestEvictedKeyNoFullBurst(t *testing.T) {
	now := time.Unix(0, 0)
	for _, c := range []struct {
		name             string
		burst, initial   int
		wantAfterEvicted int
	}{
		{"уменьшенный запас", 20, 5, 5},
		{"initial не больше burst", 3, 10, 3},
		{"initial не меньше 1", 20, 0, 1},
	} {
		t.Run(c.name, func(t *testing.T) {
			l := New(0.0001, c.burst, 2, func() time.Time { return now }).WithInitial(c.initial)
			drain := func(k string) int {
				n := 0
				for ok, _ := l.Allow(k); ok; ok, _ = l.Allow(k) {
					n++
				}
				return n
			}
			drain("a")
			l.Allow("b")
			l.Allow("c") // вытесняет "a"
			if got := drain("a"); got != c.wantAfterEvicted {
				t.Fatalf("после вытеснения %d запросов, want %d", got, c.wantAfterEvicted)
			}
			if st := l.Stats(); st.Evictions < 2 || st.Denied == 0 {
				t.Fatalf("счётчики: %+v", st)
			}
		})
	}
}

func TestSubnetKey(t *testing.T) {
	for in, want := range map[string]string{
		"203.0.113.5":          "203.0.113.0/24",
		"203.0.113.250":        "203.0.113.0/24",
		"::ffff:192.0.2.1":     "192.0.2.0/24",
		"2001:db8:1:2:3:4:5:6": "2001:db8:1:2::/64",
		"2001:db8:1:2::ffff":   "2001:db8:1:2::/64",
		"2001:db8:1:3::1":      "2001:db8:1:3::/64",
		"не-ip":                "не-ip",
	} {
		if got := SubnetKey(in); got != want {
			t.Errorf("%s: %s, want %s", in, got, want)
		}
	}
}

func TestSubnetLimit(t *testing.T) {
	now := time.Unix(0, 0)
	for _, c := range []struct {
		name    string
		ip      func(i int) string
		allowed int // всего пропущено из 200 разных IP по 1 запросу
	}{
		{"много IP в одной /24", func(i int) string { return fmt.Sprintf("198.51.100.%d", i%250+1) }, 30},
		{"много IP в одной /64", func(i int) string { return fmt.Sprintf("2001:db8:0:1::%x", i+1) }, 30},
		{"разные /24 — не ограничены подсетью", func(i int) string { return fmt.Sprintf("10.%d.%d.1", i/200, i%200) }, 200},
	} {
		t.Run(c.name, func(t *testing.T) {
			sub := New(0.0001, 30, 1000, func() time.Time { return now })
			l := New(0.0001, 20, 1000, func() time.Time { return now }).WithInitial(5).WithSubnet(sub)
			n := 0
			for i := range 200 {
				if ok, _ := l.Allow(c.ip(i)); ok {
					n++
				}
			}
			if n != c.allowed {
				t.Fatalf("пропущено %d, want %d", n, c.allowed)
			}
			if c.allowed < 200 && l.Stats().DeniedSubnet != uint64(200-c.allowed) {
				t.Fatalf("DeniedSubnet %+v", l.Stats())
			}
		})
	}
}

func TestConcurrent(t *testing.T) {
	sub := New(1, 100, 50, nil)
	l := New(1, 10, 50, nil).WithInitial(3).WithSubnet(sub)
	var wg sync.WaitGroup
	var allowed atomic.Int64
	for g := range 16 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range 500 {
				if ok, _ := l.Allow(fmt.Sprintf("192.0.%d.%d", g, i%200)); ok {
					allowed.Add(1)
				}
				_ = l.Stats()
			}
		}()
	}
	wg.Wait()
	if l.Len() > 50 || sub.Len() > 50 {
		t.Fatalf("память: %d/%d", l.Len(), sub.Len())
	}
	// 16 подсетей × (100 запас + ≈1/с) — с запасом на время теста.
	if a := allowed.Load(); a == 0 || a > 16*100+200 {
		t.Fatalf("пропущено %d", a)
	}
}
