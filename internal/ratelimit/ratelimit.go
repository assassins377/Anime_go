// Package ratelimit — ограничение частоты запросов по IP (token bucket) с ограниченной памятью.
package ratelimit

import (
	"container/list"
	"math"
	"net"
	"net/http"
	"net/netip"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Limiter — token bucket на ключ (IP). Число ключей не больше MaxKeys: при переполнении
// вытесняется ключ, к которому дольше всего не обращались (LRU). Вытесненный клиент
// получает полный bucket — это осознанная уступка ради ограниченной памяти.
type Limiter struct {
	rate    float64 // токенов в секунду
	burst   float64
	maxKeys int
	now     func() time.Time

	mu    sync.Mutex
	lru   *list.List // фронт — самый свежий
	items map[string]*list.Element
}

type bucket struct {
	key    string
	tokens float64
	last   time.Time
}

// New: rate запросов/с в среднем, burst — запас, maxKeys — предел числа отслеживаемых IP.
func New(rate float64, burst, maxKeys int, now func() time.Time) *Limiter {
	if now == nil {
		now = time.Now
	}
	return &Limiter{rate: rate, burst: float64(burst), maxKeys: max(maxKeys, 1), now: now,
		lru: list.New(), items: map[string]*list.Element{}}
}

// Allow тратит токен ключа. При отказе возвращает время до следующего токена.
func (l *Limiter) Allow(key string) (bool, time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	var b *bucket
	if el, ok := l.items[key]; ok {
		b = el.Value.(*bucket)
		l.lru.MoveToFront(el)
		b.tokens = math.Min(l.burst, b.tokens+now.Sub(b.last).Seconds()*l.rate)
		b.last = now
	} else {
		for len(l.items) >= l.maxKeys {
			old := l.lru.Back()
			delete(l.items, old.Value.(*bucket).key)
			l.lru.Remove(old)
		}
		b = &bucket{key: key, tokens: l.burst, last: now}
		l.items[key] = l.lru.PushFront(b)
	}
	if b.tokens >= 1 {
		b.tokens--
		return true, 0
	}
	return false, time.Duration((1 - b.tokens) / l.rate * float64(time.Second))
}

// Len — число отслеживаемых ключей.
func (l *Limiter) Len() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.items)
}

// RetryAfterSeconds — значение заголовка Retry-After (целые секунды, не меньше 1).
func RetryAfterSeconds(d time.Duration) string {
	return strconv.Itoa(max(1, int(math.Ceil(d.Seconds()))))
}

// ClientIP — IP клиента. X-Forwarded-For учитывается, только если соединение пришло
// с loopback (локальный Caddy) и trustLoopbackProxy включён; берётся последний адрес
// цепочки — его дописал сам Caddy, остальные мог подделать клиент.
// IPv6 агрегируется до /64, чтобы один клиент не получал бесконечно много bucket'ов.
func ClientIP(r *http.Request, trustLoopbackProxy bool) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	addr, err := netip.ParseAddr(host)
	if err != nil {
		return host
	}
	addr = addr.Unmap()
	if trustLoopbackProxy && addr.IsLoopback() {
		if xff := r.Header.Values("X-Forwarded-For"); len(xff) > 0 {
			parts := strings.Split(xff[len(xff)-1], ",")
			if a, err := netip.ParseAddr(strings.TrimSpace(parts[len(parts)-1])); err == nil {
				addr = a.Unmap()
			}
		}
	}
	if addr.Is6() {
		p, _ := addr.Prefix(64)
		return p.String()
	}
	return addr.String()
}
