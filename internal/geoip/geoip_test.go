package geoip

import (
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"testing"

	"github.com/maxmind/mmdbwriter"
	"github.com/maxmind/mmdbwriter/mmdbtype"
)

// writeDB — синтетическая база MMDB, собранная в тесте (mmdbwriter, Apache-2.0). Это НЕ настоящая
// база GeoIP: диапазоны и страны выдуманы, файл проверяет только чтение формата и правила выбора поля.
func writeDB(t *testing.T, dbType string, recs map[string]mmdbtype.Map) string {
	t.Helper()
	w, err := mmdbwriter.New(mmdbwriter.Options{DatabaseType: dbType, IPVersion: 6, RecordSize: 24, IncludeReservedNetworks: true, Description: map[string]string{"en": "synthetic test database"}})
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

func country(code string) mmdbtype.Map {
	return mmdbtype.Map{"iso_code": mmdbtype.String(code)}
}

func TestDBCountry(t *testing.T) {
	p := writeDB(t, "Test-Country-Synthetic", map[string]mmdbtype.Map{
		"1.0.0.0/24":     {"country": country("JP")},
		"2.0.0.0/24":     {"registered_country": country("DE")}, // только страна регистрации
		"3.0.0.0/24":     {"country": country("WW")},            // псевдокод
		"4.0.0.0/24":     {"country": mmdbtype.Map{"iso_code": mmdbtype.Uint32(7)}},
		"2a00:1450::/32": {"country": country("RU")},
		"10.0.0.0/8":     {"country": country("US")}, // даже если база отвечает — частный адрес
	})
	db, err := Open(p)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for ip, want := range map[string]string{
		"1.0.0.1": "JP", "::ffff:1.0.0.1": "JP", "2a00:1450::1": "RU",
		"2.0.0.1": "", "3.0.0.1": "", "4.0.0.1": "", "5.0.0.1": "",
		"10.1.2.3": "", "127.0.0.1": "", "::1": "", "192.0.2.1": "", "2001:db8::1": "", "100.64.0.1": "", "fe80::1": "", "fc00::1": "",
	} {
		if got := db.Country(netip.MustParseAddr(ip)); got != want {
			t.Errorf("%s: %q, ждали %q", ip, got, want)
		}
	}
	if db.DBIP() {
		t.Fatal("синтетическая база не DB-IP")
	}
	var nilDB *DB
	if nilDB.Country(netip.MustParseAddr("1.0.0.1")) != "" || (None{}).Country(netip.MustParseAddr("1.0.0.1")) != "" {
		t.Fatal("без базы страна должна быть неизвестна")
	}
}

func TestOpenRejectsBadFiles(t *testing.T) {
	dir := t.TempDir()
	junk := filepath.Join(dir, "junk.mmdb")
	_ = os.WriteFile(junk, []byte("not a database"), 0o600)
	for _, p := range []string{filepath.Join(dir, "missing.mmdb"), junk, writeDB(t, "GeoLite2-ASN", map[string]mmdbtype.Map{"1.0.0.0/24": {}})} {
		if _, err := Open(p); err == nil {
			t.Errorf("%s: открылось", filepath.Base(p))
		}
	}
	// Усечённый файл (частично скопированная при обновлении база) — тоже отказ.
	good, _ := os.ReadFile(writeDB(t, "Test-Country-Synthetic", map[string]mmdbtype.Map{"1.0.0.0/24": {"country": country("JP")}}))
	cut := filepath.Join(dir, "cut.mmdb")
	_ = os.WriteFile(cut, good[:len(good)/2], 0o600)
	if _, err := Open(cut); err == nil {
		t.Error("усечённая база открылась")
	}
}

func TestAllowed(t *testing.T) {
	for _, c := range []struct {
		terr, country string
		want          bool
	}{
		{"WW", "", true}, {"WW", "JP", true}, {"JP", "JP", true}, {"RU,JP", "JP", true}, {"RU,KZ", "JP", false},
		{"JP", "", false}, {"RU,KZ", "WW", false}, {"XX", "XX", false}, {"jp", "JP", false}, {"", "JP", false},
	} {
		if got := Allowed(c.terr, c.country); got != c.want {
			t.Errorf("Allowed(%q,%q)=%v", c.terr, c.country, got)
		}
	}
}

// TestRealDB — проверка на настоящей базе, если она указана (GEOIP_TEST_DB); в CI не обязательна,
// в репозитории базы нет.
func TestRealDB(t *testing.T) {
	p := os.Getenv("GEOIP_TEST_DB")
	if p == "" {
		t.Skip("GEOIP_TEST_DB не задан")
	}
	db, err := Open(p)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	t.Logf("тип %s, DB-IP=%v", db.Type, db.DBIP())
	for _, ip := range []string{"8.8.8.8", "77.88.8.8", "2a02:6b8::feed:0ff", "1.1.1.1"} {
		if c := db.Country(netip.MustParseAddr(ip)); Code(c) == "" {
			t.Errorf("%s: страна не найдена", ip)
		} else {
			t.Logf("%s → %s", ip, c)
		}
	}
	if c := db.Country(netip.MustParseAddr("192.168.1.1")); c != "" {
		t.Errorf("частный адрес: %q", c)
	}
}
