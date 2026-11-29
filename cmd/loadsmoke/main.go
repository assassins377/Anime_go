// Command loadsmoke — ограниченный воспроизводимый нагрузочный прогон по ЛОКАЛЬНОМУ экземпляру (ADR 0024).
//
// Только loopback (127.0.0.0/8, ::1, localhost): внешний адрес — отказ, флага обхода нет.
// Жёсткие пределы: concurrency ≤ 32, длительность ≤ 60 с, запросов ≤ 20000. Это синтетический
// smoke/performance-прогон, а не доказательство ёмкости сервера.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"
)

// Пределы прогона.
const (
	MaxConcurrency = 32
	MaxDuration    = 60 * time.Second
	MaxRequests    = 20000
	MaxWarmup      = 10 * time.Second
)

// DefaultPaths — публичная смесь: главная, каталог, поиск, жанры, тайтл и серия из seed.
const DefaultPaths = "/,/catalog,/catalog?sort=year,/search?q=вож,/genres,/anime/frieren,/anime/frieren/episodes/1,/livez"

// Options — параметры прогона.
type Options struct {
	Base        string
	Paths       []string
	Concurrency int
	Duration    time.Duration
	Requests    int
	Warmup      time.Duration
	Timeout     time.Duration
}

// Stat — итог по одному пути.
type Stat struct {
	Path     string         `json:"path"`
	Requests int            `json:"requests"`
	Errors   int            `json:"errors"` // транспорт/таймаут
	Codes    map[string]int `json:"codes"`
	P50ms    float64        `json:"p50_ms"`
	P95ms    float64        `json:"p95_ms"`
	P99ms    float64        `json:"p99_ms"`
	MaxMs    float64        `json:"max_ms"`
	lat      []time.Duration
}

// Report — итог прогона.
type Report struct {
	Base        string    `json:"base"`
	Concurrency int       `json:"concurrency"`
	Elapsed     float64   `json:"elapsed_s"`
	Requests    int       `json:"requests"`
	Errors      int       `json:"errors"`
	Non2xx      int       `json:"non_2xx"`
	RPS         float64   `json:"rps"`
	Total       Stat      `json:"total"`
	Paths       []Stat    `json:"paths"`
	GoMaxProcs  int       `json:"client_gomaxprocs"`
	Started     time.Time `json:"started"`
	Scope       string    `json:"scope"`
}

func main() {
	var o Options
	var paths string
	flag.StringVar(&o.Base, "base", "http://127.0.0.1:8081", "базовый URL локального экземпляра (только loopback)")
	flag.StringVar(&paths, "paths", DefaultPaths, "пути через запятую (по кругу)")
	flag.IntVar(&o.Concurrency, "c", 8, "одновременных клиентов (≤ 32)")
	flag.DurationVar(&o.Duration, "d", 15*time.Second, "длительность (≤ 60s)")
	flag.IntVar(&o.Requests, "n", 5000, "предел запросов (≤ 20000)")
	flag.DurationVar(&o.Warmup, "warmup", 2*time.Second, "прогрев, не учитывается (≤ 10s)")
	flag.DurationVar(&o.Timeout, "timeout", 5*time.Second, "таймаут запроса")
	out := flag.String("out", "", "файл для JSON-отчёта (иначе stdout)")
	flag.Parse()
	o.Paths = strings.Split(paths, ",")
	if err := o.Validate(); err != nil {
		fmt.Fprintln(os.Stderr, "loadsmoke:", err)
		os.Exit(2)
	}
	rep, err := Run(context.Background(), o)
	if err != nil {
		fmt.Fprintln(os.Stderr, "loadsmoke:", err)
		os.Exit(1)
	}
	b, _ := json.MarshalIndent(rep, "", "  ")
	if *out != "" {
		if err := os.WriteFile(*out, append(b, '\n'), 0o644); err != nil {
			fmt.Fprintln(os.Stderr, "loadsmoke:", err)
			os.Exit(1)
		}
	} else {
		fmt.Println(string(b))
	}
}

// Validate проверяет пределы и то, что цель — loopback.
func (o *Options) Validate() error {
	u, err := url.Parse(o.Base)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil || (u.Path != "" && u.Path != "/") || u.RawQuery != "" {
		return fmt.Errorf("base %q: ожидается http(s)://host:port без пути", o.Base)
	}
	if !loopback(u.Hostname()) {
		return fmt.Errorf("base %q: разрешён только локальный экземпляр (127.0.0.1, ::1, localhost)", o.Base)
	}
	o.Base = strings.TrimRight(o.Base, "/")
	if o.Concurrency < 1 || o.Concurrency > MaxConcurrency {
		return fmt.Errorf("c: 1..%d", MaxConcurrency)
	}
	if o.Duration <= 0 || o.Duration > MaxDuration {
		return fmt.Errorf("d: (0, %v]", MaxDuration)
	}
	if o.Requests < 1 || o.Requests > MaxRequests {
		return fmt.Errorf("n: 1..%d", MaxRequests)
	}
	if o.Warmup < 0 || o.Warmup > MaxWarmup {
		return fmt.Errorf("warmup: [0, %v]", MaxWarmup)
	}
	if o.Timeout <= 0 || o.Timeout > 30*time.Second {
		return errors.New("timeout: (0, 30s]")
	}
	if len(o.Paths) == 0 {
		return errors.New("paths пуст")
	}
	for _, p := range o.Paths {
		if !strings.HasPrefix(p, "/") || strings.HasPrefix(p, "//") || strings.ContainsAny(p, " \r\n") {
			return fmt.Errorf("путь %q: ожидается локальный путь", p)
		}
	}
	return nil
}

func loopback(h string) bool {
	if h == "localhost" {
		return true
	}
	ip := net.ParseIP(h)
	return ip != nil && ip.IsLoopback()
}

// Run выполняет прогрев и измеряемый прогон.
func Run(ctx context.Context, o Options) (Report, error) {
	tr := &http.Transport{MaxIdleConnsPerHost: o.Concurrency, MaxConnsPerHost: o.Concurrency, Proxy: nil,
		DialContext: (&net.Dialer{Timeout: o.Timeout}).DialContext}
	defer tr.CloseIdleConnections()
	cl := &http.Client{Transport: tr, Timeout: o.Timeout,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }} // 303 ageGate = ошибка конфигурации прогона, видна в кодах
	ageCk, err := confirmAge(ctx, cl, o.Base)
	if err != nil {
		return Report{}, fmt.Errorf("подтверждение возраста: %w", err)
	}
	one := func(ctx context.Context, p string) (int, time.Duration, error) {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, o.Base+p, nil)
		if err != nil {
			return 0, 0, err
		}
		req.AddCookie(ageCk)
		start := time.Now()
		resp, err := cl.Do(req)
		if err != nil {
			return 0, time.Since(start), err
		}
		_, _ = io.Copy(io.Discard, resp.Body)
		resp.Body.Close()
		return resp.StatusCode, time.Since(start), nil
	}
	// Прогрев: не дольше Warmup, последовательно по всем путям.
	if o.Warmup > 0 {
		wctx, cancel := context.WithTimeout(ctx, o.Warmup)
		for i := 0; wctx.Err() == nil && i < 4*len(o.Paths); i++ {
			_, _, _ = one(wctx, o.Paths[i%len(o.Paths)])
		}
		cancel()
	}
	rctx, cancel := context.WithTimeout(ctx, o.Duration)
	defer cancel()
	stats := make([]Stat, len(o.Paths))
	for i, p := range o.Paths {
		stats[i] = Stat{Path: p, Codes: map[string]int{}}
	}
	var mu sync.Mutex
	next := 0
	take := func() (int, bool) {
		mu.Lock()
		defer mu.Unlock()
		if next >= o.Requests || rctx.Err() != nil {
			return 0, false
		}
		next++
		return (next - 1) % len(o.Paths), true
	}
	start := time.Now()
	var wg sync.WaitGroup
	for range o.Concurrency {
		wg.Go(func() {
			for {
				i, ok := take()
				if !ok {
					return
				}
				code, d, err := one(rctx, o.Paths[i])
				if err != nil && rctx.Err() != nil {
					return // запрос оборван концом прогона — не считаем
				}
				mu.Lock()
				s := &stats[i]
				s.Requests++
				if err != nil {
					s.Errors++
					s.Codes["error"]++
				} else {
					s.Codes[fmt.Sprint(code)]++
				}
				s.lat = append(s.lat, d)
				mu.Unlock()
			}
		})
	}
	wg.Wait()
	el := time.Since(start)
	rep := Report{Base: o.Base, Concurrency: o.Concurrency, Elapsed: round(el.Seconds()), GoMaxProcs: runtime.GOMAXPROCS(0), Started: start.UTC(),
		Scope: "синтетический прогон локального экземпляра; не измерение ёмкости production-сервера"}
	total := Stat{Path: "*", Codes: map[string]int{}}
	for i := range stats {
		s := &stats[i]
		finish(s)
		total.Requests += s.Requests
		total.Errors += s.Errors
		total.lat = append(total.lat, s.lat...)
		for k, v := range s.Codes {
			total.Codes[k] += v
			if !strings.HasPrefix(k, "2") {
				rep.Non2xx += v
			}
		}
	}
	finish(&total)
	rep.Paths, rep.Total, rep.Requests, rep.Errors = stats, total, total.Requests, total.Errors
	if el > 0 {
		rep.RPS = round(float64(total.Requests) / el.Seconds())
	}
	return rep, nil
}

func finish(s *Stat) {
	sort.Slice(s.lat, func(i, j int) bool { return s.lat[i] < s.lat[j] })
	s.P50ms, s.P95ms, s.P99ms = pct(s.lat, 50), pct(s.lat, 95), pct(s.lat, 99)
	if n := len(s.lat); n > 0 {
		s.MaxMs = ms(s.lat[n-1])
	}
}

// pct — перцентиль nearest-rank по отсортированному срезу.
func pct(l []time.Duration, p int) float64 {
	if len(l) == 0 {
		return 0
	}
	i := (p*len(l)+99)/100 - 1
	if i < 0 {
		i = 0
	}
	return ms(l[i])
}

func ms(d time.Duration) float64 { return round(float64(d.Microseconds()) / 1000) }

func round(v float64) float64 { return float64(int64(v*100+0.5)) / 100 }

// confirmAge проходит GET+POST /age (CSRF) и возвращает подписанную cookie. Значение не логирует.
func confirmAge(ctx context.Context, cl *http.Client, base string) (*http.Cookie, error) {
	base = strings.TrimRight(base, "/")
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/age", nil)
	if err != nil {
		return nil, err
	}
	resp, err := cl.Do(req)
	if err != nil {
		return nil, err
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("GET /age: %s", resp.Status)
	}
	const marker = `name="_csrf" value="`
	i := strings.Index(string(body), marker)
	if i < 0 {
		return nil, errors.New("нет поля _csrf")
	}
	tok := string(body)[i+len(marker):]
	if j := strings.Index(tok, `"`); j >= 0 {
		tok = tok[:j]
	} else {
		return nil, errors.New("нет поля _csrf")
	}
	form := url.Values{"next": {"/"}, "confirm": {"yes"}, "_csrf": {tok}}
	preq, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/age", strings.NewReader(form.Encode()))
	if err != nil {
		return nil, err
	}
	preq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	for _, c := range resp.Cookies() {
		preq.AddCookie(c)
	}
	presp, err := cl.Do(preq)
	if err != nil {
		return nil, err
	}
	_, _ = io.Copy(io.Discard, presp.Body)
	presp.Body.Close()
	for _, c := range presp.Cookies() {
		if c.Name == "age_ok" && strings.HasPrefix(c.Value, "v2.") {
			cc := *c
			return &cc, nil
		}
	}
	return nil, errors.New("нет подписанной cookie age_ok")
}
