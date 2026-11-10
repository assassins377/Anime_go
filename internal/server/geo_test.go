package server

import (
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
)

// fakeGeo — синтетический резолвер (не база GeoIP): 1.0.0.1 → JP, 2a00:1450::1 → JP, 8.8.8.8 → US.
type fakeGeo map[string]string

func (f fakeGeo) Country(ip netip.Addr) string { return f[ip.Unmap().String()] }

var testGeo = fakeGeo{"1.0.0.1": "JP", "2a00:1450::1": "JP", "8.8.8.8": "US", "1.0.0.2": "WW", "1.0.0.3": "jp"}

func geoClient(t *testing.T, geo bool, credit bool) *adminClient {
	t.Helper()
	root := hlsDir(t)
	c, fa := newAdminClientWith(t, true, func(d *Deps) {
		d.Playback, d.HLS, d.TrustLoopbackProxy, d.GeoCredit = fakePlayback{}, root, true, credit
		if geo {
			d.Geo = testGeo
		}
	})
	fa.hasTOTP = true
	login(t, c)
	return c
}

// ADR 0022: эпизод 3 — права только на JP. Страна — из адреса соединения или XFF только от loopback;
// неизвестная страна (нет базы, частный адрес, псевдокод) — только права WW (эпизод 1).
func TestGeoTerritoryHLS(t *testing.T) {
	c := geoClient(t, true, false)
	get := func(method, path, remote string, hdr map[string]string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, nil)
		r.RemoteAddr = remote
		for k, v := range hdr {
			r.Header.Set(k, v)
		}
		return c.do(r)
	}
	files := []string{"master.m3u8", "480p/index.m3u8", "480p/init_0.mp4", "480p/seg_00000.m4s", "a1/index.m3u8", "a1/init_3.mp4", "a1/seg_00000.m4s", "subs/s0.m3u8", "subs/s0.vtt"}
	for _, remote := range []string{"1.0.0.1:5000", "[2a00:1450::1]:5000", "[::ffff:1.0.0.1]:5000"} {
		for _, f := range files {
			if r := get(http.MethodGet, "/media/hls/3/"+f, remote, nil); r.Code != 200 {
				t.Fatalf("JP %s %s: %d", remote, f, r.Code)
			}
		}
		if r := get(http.MethodHead, "/media/hls/3/480p/seg_00000.m4s", remote, nil); r.Code != 200 {
			t.Fatalf("HEAD JP: %d", r.Code)
		}
		if r := get(http.MethodGet, "/media/hls/3/480p/seg_00000.m4s", remote, map[string]string{"Range": "bytes=0-3"}); r.Code != http.StatusPartialContent {
			t.Fatalf("Range JP: %d", r.Code)
		}
	}
	// Через Caddy (loopback): страна по последнему адресу XFF.
	if r := get(http.MethodGet, "/media/hls/3/master.m3u8", "127.0.0.1:4000", map[string]string{"X-Forwarded-For": "1.0.0.1"}); r.Code != 200 {
		t.Fatalf("JP через прокси: %d", r.Code)
	}
	deny := []struct {
		name, remote string
		hdr          map[string]string
	}{
		{"US", "8.8.8.8:1", nil},
		{"неизвестный адрес", "9.9.9.9:1", nil},
		{"частный", "10.0.0.5:1", nil},
		{"IPv6 US-подмена XFF", "[2001:4860::1]:1", map[string]string{"X-Forwarded-For": "1.0.0.1"}},
		{"XFF не от loopback", "8.8.8.8:1", map[string]string{"X-Forwarded-For": "1.0.0.1", "X-Real-IP": "1.0.0.1"}},
		{"CF-IPCountry", "8.8.8.8:1", map[string]string{"CF-IPCountry": "JP", "X-Country-Code": "JP"}},
		{"XFF: JP в начале цепочки", "127.0.0.1:1", map[string]string{"X-Forwarded-For": "1.0.0.1, 8.8.8.8"}},
		{"loopback без XFF", "127.0.0.1:1", nil},
		{"loopback, мусор в XFF", "127.0.0.1:1", map[string]string{"X-Forwarded-For": "JP"}},
		{"псевдокод WW из базы", "1.0.0.2:1", nil},
		{"строчный код из базы", "1.0.0.3:1", nil},
	}
	for _, d := range deny {
		for _, f := range files {
			r := get(http.MethodGet, "/media/hls/3/"+f, d.remote, d.hdr)
			if r.Code != http.StatusNotFound || strings.Contains(r.Body.String(), "EXTM3U") {
				t.Fatalf("%s %s: %d", d.name, f, r.Code)
			}
			if r.Header().Get("Cache-Control") != "private, no-store" || !strings.Contains(strings.Join(r.Header().Values("Vary"), ","), "Cookie") {
				t.Fatalf("%s: заголовки кэша %v", d.name, r.Header())
			}
		}
		// Права WW доступны отовсюду, в том числе при неизвестной стране.
		if r := get(http.MethodGet, "/media/hls/1/master.m3u8", d.remote, d.hdr); r.Code != 200 {
			t.Fatalf("%s: WW недоступно: %d", d.name, r.Code)
		}
	}
	// Отказ не раскрывает страну и адрес.
	r := get(http.MethodGet, "/media/hls/3/master.m3u8", "8.8.8.8:1", nil)
	if b := r.Body.String(); strings.Contains(b, "US") || strings.Contains(b, "8.8.8.8") {
		t.Fatal("в ответе страна или адрес")
	}
}

func TestGeoMissingDBOnlyWorldwide(t *testing.T) {
	c := geoClient(t, false, false)
	r := httptest.NewRequest(http.MethodGet, "/media/hls/3/master.m3u8", nil)
	r.RemoteAddr = "1.0.0.1:1"
	if w := c.do(r); w.Code != http.StatusNotFound {
		t.Fatalf("без базы JP-права открылись: %d", w.Code)
	}
	r = httptest.NewRequest(http.MethodGet, "/media/hls/1/master.m3u8", nil)
	r.RemoteAddr = "1.0.0.1:1"
	if w := c.do(r); w.Code != 200 {
		t.Fatalf("без базы WW: %d", w.Code)
	}
}

func TestGeoEpisodePlayer(t *testing.T) {
	c := geoClient(t, true, true)
	page := func(remote string) string {
		r := httptest.NewRequest(http.MethodGet, "/anime/lantern/episodes/3", nil)
		r.RemoteAddr = remote
		w := c.do(r)
		if w.Header().Get("Cache-Control") != "private, no-store" {
			t.Fatalf("страница серии кэшируется: %q", w.Header().Get("Cache-Control"))
		}
		return w.Body.String()
	}
	if b := page("1.0.0.1:1"); !strings.Contains(b, `data-src="/media/hls/3/master.m3u8"`) || !strings.Contains(b, "https://db-ip.com") {
		t.Fatal("JP: плеера или ссылки DB-IP нет")
	}
	if b := page("8.8.8.8:1"); strings.Contains(b, "<video") || !strings.Contains(b, "сейчас недоступно") || strings.Contains(b, "8.8.8.8") {
		t.Fatal("US: плеер показан или утечка адреса")
	}
}
