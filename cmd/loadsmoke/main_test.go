package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func handleFakeAge(w http.ResponseWriter, r *http.Request) bool {
	if r.URL.Path != "/age" {
		return false
	}
	if r.Method == http.MethodGet {
		_, _ = w.Write([]byte(`<form method="post"><input type="hidden" name="_csrf" value="tok"></form>`))
		return true
	}
	if err := r.ParseForm(); err != nil || r.FormValue("_csrf") != "tok" || r.FormValue("confirm") != "yes" {
		http.Error(w, "csrf", http.StatusForbidden)
		return true
	}
	http.SetCookie(w, &http.Cookie{Name: "age_ok", Value: "v2.1.2.test", Path: "/"})
	http.Redirect(w, r, "/", http.StatusSeeOther)
	return true
}

func TestValidateRefusesNonLoopbackAndLimits(t *testing.T) {
	ok := Options{Base: "http://127.0.0.1:8081", Paths: []string{"/"}, Concurrency: 4, Duration: time.Second, Requests: 10, Timeout: time.Second}
	if err := ok.Validate(); err != nil {
		t.Fatal(err)
	}
	for name, mut := range map[string]func(*Options){
		"public":    func(o *Options) { o.Base = "https://example.com" },
		"lan":       func(o *Options) { o.Base = "http://192.168.0.10:8081" },
		"any":       func(o *Options) { o.Base = "http://0.0.0.0:8081" },
		"userinfo":  func(o *Options) { o.Base = "http://x@127.0.0.1:8081" },
		"lookalike": func(o *Options) { o.Base = "http://127.0.0.1.example.com" },
		"scheme":    func(o *Options) { o.Base = "ftp://127.0.0.1" },
		"c":         func(o *Options) { o.Concurrency = 33 },
		"d":         func(o *Options) { o.Duration = 2 * time.Minute },
		"n":         func(o *Options) { o.Requests = 20001 },
		"warm":      func(o *Options) { o.Warmup = time.Minute },
		"path":      func(o *Options) { o.Paths = []string{"//evil.example/"} },
	} {
		o := ok
		mut(&o)
		if err := o.Validate(); err == nil {
			t.Errorf("%s: ожидался отказ", name)
		}
	}
}

func TestRunCountsAndPercentiles(t *testing.T) {
	var hits, noCookie atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if handleFakeAge(w, r) {
			return
		}
		hits.Add(1)
		if c, err := r.Cookie("age_ok"); err != nil || !strings.HasPrefix(c.Value, "v2.") {
			noCookie.Add(1)
		}
		if strings.HasPrefix(r.URL.Path, "/bad") {
			w.WriteHeader(500)
			return
		}
		if r.URL.Path == "/slow" {
			time.Sleep(50 * time.Millisecond)
		}
	}))
	defer srv.Close()
	o := Options{Base: srv.URL, Paths: []string{"/ok", "/bad", "/slow"}, Concurrency: 3, Duration: 10 * time.Second, Requests: 30, Timeout: time.Second}
	if err := o.Validate(); err != nil {
		t.Fatal(err)
	}
	rep, err := Run(context.Background(), o)
	if err != nil {
		t.Fatal(err)
	}
	if rep.Requests != 30 || hits.Load() != 30 || noCookie.Load() != 0 {
		t.Fatalf("запросов %d, на сервере %d, без cookie %d", rep.Requests, hits.Load(), noCookie.Load())
	}
	if rep.Non2xx != 10 || rep.Paths[1].Codes["500"] != 10 || rep.Errors != 0 {
		t.Fatalf("коды: %+v", rep.Paths)
	}
	if s := rep.Paths[2]; s.P50ms < 50 || s.P95ms < s.P50ms || s.MaxMs < s.P95ms {
		t.Fatalf("перцентили: %+v", s)
	}
}

func TestRunTimeoutCountedAsError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if handleFakeAge(w, r) {
			return
		}
		time.Sleep(300 * time.Millisecond)
	}))
	defer srv.Close()
	rep, err := Run(context.Background(), Options{Base: srv.URL, Paths: []string{"/"}, Concurrency: 2, Duration: 5 * time.Second, Requests: 4, Timeout: 50 * time.Millisecond})
	if err != nil || rep.Errors != 4 {
		t.Fatalf("%+v %v", rep, err)
	}
}

func TestPct(t *testing.T) {
	l := make([]time.Duration, 100)
	for i := range l {
		l[i] = time.Duration(i+1) * time.Millisecond
	}
	if pct(l, 50) != 50 || pct(l, 95) != 95 || pct(l, 99) != 99 || pct(nil, 50) != 0 {
		t.Fatal(pct(l, 50), pct(l, 95))
	}
}
