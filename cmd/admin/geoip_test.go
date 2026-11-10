package main

import (
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/maxmind/mmdbwriter"
	"github.com/maxmind/mmdbwriter/mmdbtype"
)

func writeTestDB(t *testing.T, recs map[string]mmdbtype.Map) string {
	t.Helper()
	w, err := mmdbwriter.New(mmdbwriter.Options{DatabaseType: "Test-Country-Synthetic", IPVersion: 6, RecordSize: 24, IncludeReservedNetworks: true, Description: map[string]string{"en": "synthetic test database"}})
	if err != nil {
		t.Fatal(err)
	}
	for cidr, rec := range recs {
		_, n, err := net.ParseCIDR(cidr)
		if err != nil {
			t.Fatal(err)
		}
		if err := w.Insert(n, rec); err != nil {
			t.Fatal(err)
		}
	}
	p := filepath.Join(t.TempDir(), "test.mmdb")
	f, err := os.Create(p)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.WriteTo(f); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestGeoipCheck(t *testing.T) {
	p := writeTestDB(t, map[string]mmdbtype.Map{
		"8.8.8.0/24":   {"country": mmdbtype.Map{"iso_code": mmdbtype.String("US")}},
		"77.88.8.0/24": {"country": mmdbtype.Map{"iso_code": mmdbtype.String("RU")}},
		"9.9.9.0/24":   {"country": mmdbtype.Map{"iso_code": mmdbtype.String("DE")}},
	})
	if err := geoipCheck([]string{p, "8.8.8.8=US", "77.88.8.8=RU"}); err != nil {
		t.Fatalf("ожидали успех: %v", err)
	}
	if err := geoipCheck([]string{p, "8.8.8.8=RU"}); err == nil {
		t.Fatal("ожидали отказ при неверной стране")
	}
	if err := geoipCheck([]string{p, "1.2.3.4"}); err == nil {
		t.Fatal("ожидали отказ: публичный адрес без записи")
	}
	if err := geoipCheck([]string{p, "127.0.0.1"}); err != nil {
		t.Fatalf("loopback без ожидаемой страны — неизвестна, не ошибка: %v", err)
	}
	if err := geoipCheck(nil); err == nil || !strings.Contains(err.Error(), "usage:") {
		t.Fatalf("без аргументов: %v", err)
	}
	if err := geoipCheck([]string{filepath.Join(t.TempDir(), "нет.mmdb")}); err == nil {
		t.Fatal("отсутствующий файл открылся")
	}
}
