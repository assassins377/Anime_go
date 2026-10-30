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
	"sync/atomic"
	"time"
)

// Limiter — token bucket на ключ (IP). Число ключей не больше MaxKeys: при переполнении
// вытесняется ключ, к которому дольше всего не обращались (LRU). Новый (или вытесненный)
// ключ стартует с уменьшенным запасом initial, а не с полным burst, поэтому вытеснение не
// даёт свежий полный burst. Дополнительно (WithSubnet) запрос списывается и с агрегатного
// bucket'а подсети (/24 IPv4, /64 IPv6): много IP одной сети делят общий лимит.
// Область — один процесс (ADR 0004); при нескольких серверах нужен общий лимитер.
type Limiter struct {
	rate    float64 // токенов в секунду
	burst   float64
	initial float64 // запас нового/вытесненного ключа
	maxKeys int
	subnet  *Limiter

	evictions atomic.Uint64
	denied    atomic.Uint64 // отказы по ключу (IP)
	deniedNet atomic.Uint64 // отказы по подсети
	now       func() time.Time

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
	return &Limiter{rate: rate, burst: float64(burst), initial: float64(burst), maxKeys: max(maxKeys, 1), now: now,
		lru: list.New(), items: map[string]*list.Element{}}
}

// WithInitial задаёт запас нового/вытесненного ключа (не больше burst, не меньше 1).
func (l *Limiter) WithInitial(n int) *Limiter {
	l.initial = math.Max(1, math.Min(l.burst, float64(n)))
	return l
}

// WithSubnet добавляет агрегатный лимит подсети: ключ — SubnetKey(IP).
func (l *Limiter) WithSubnet(sub *Limiter) *Limiter {
	l.subnet = sub
	return l
}

// Stats — счётчики с момента запуска.
type Stats struct {
	Keys, SubnetKeys                                 int
	Evictions, SubnetEvictions, Denied, DeniedSubnet uint64
}

// Stats возвращает счётчики (для периодической сводки в лог).
func (l *Limiter) Stats() Stats {
	s := Stats{Keys: l.Len(), Evictions: l.evictions.Load(), Denied: l.denied.Load(), DeniedSubnet: l.deniedNet.Load()}
	if l.subnet != nil {
		s.SubnetKeys, s.SubnetEvictions = l.subnet.Len(), l.subnet.evictions.Load()
	}
	return s
}

// Allow тратит токен ключа, а при WithSubnet — и токен подсети. При отказе возвращает
// время до следующего токена. Отказ по IP подсеть не списывает.
func (l *Limiter) Allow(key string) (bool, time.Duration) {
	ok, wait := l.allow(key)
	if !ok {
		l.denied.Add(1)
		return false, wait
	}
	if l.subnet != nil {
		if ok, wait = l.subnet.allow(SubnetKey(key)); !ok {
			l.deniedNet.Add(1)
			return false, wait
		}
	}
	return true, 0
}

// allow — один bucket. При отказе возвращает время до следующего токена.
func (l *Limiter) allow(key string) (bool, time.Duration) {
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
			l.evictions.Add(1)
		}
		b = &bucket{key: key, tokens: l.initial, last: now}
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
// Возвращается полный адрес; IPv6-клиент с множеством адресов ограничивается
// агрегатным bucket'ом /64 (SubnetKey).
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
	return addr.String()
}

// SubnetKey — подсеть адреса: /24 для IPv4, /64 для IPv6; не-IP ключ возвращается как есть.
func SubnetKey(ip string) string {
	addr, err := netip.ParseAddr(ip)
	if err != nil {
		return ip
	}
	addr = addr.Unmap()
	bits := 64
	if addr.Is4() {
		bits = 24
	}
	p, _ := addr.Prefix(bits)
	return p.String()
}
