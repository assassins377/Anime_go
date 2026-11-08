// Package geoip — офлайн-определение страны зрителя по локальной базе MMDB (ADR 0022).
// Никаких сетевых запросов: адрес зрителя не покидает сервер. Результат — код ISO 3166-1 alpha-2
// или "" (страна неизвестна). Неизвестная страна допускает только права на весь мир (WW).
package geoip

import (
	"errors"
	"fmt"
	"net/netip"
	"regexp"
	"strings"
	"time"

	"github.com/oschwald/maxminddb-golang/v2"
)

// Resolver — страна по адресу; "" — неизвестна (нет базы, частный/служебный адрес, нет записи, ошибка).
type Resolver interface {
	Country(ip netip.Addr) string
}

// None — базы нет: страна всегда неизвестна (доступны только права WW).
type None struct{}

func (None) Country(netip.Addr) string { return "" }

var isoRe = regexp.MustCompile(`^[A-Z]{2}$`)

// Code — проверенный код страны или "". WW, XX, ZZ, EU, AP и прочие псевдокоды стран не дают:
// иначе запись «весь мир» или ошибочный код совпадали бы по случайности.
func Code(s string) string {
	if !isoRe.MatchString(s) {
		return ""
	}
	switch s {
	case "WW", "XX", "ZZ", "EU", "AP", "UN", "QO":
		return ""
	}
	return s
}

// Public — адрес, для которого вообще имеет смысл искать страну. Частные, loopback, link-local,
// multicast, CGNAT, документационные и прочие служебные диапазоны — неизвестная страна.
func Public(ip netip.Addr) bool {
	ip = ip.Unmap()
	if !ip.IsValid() || ip.IsUnspecified() || ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() ||
		ip.IsLinkLocalMulticast() || ip.IsInterfaceLocalMulticast() || ip.IsMulticast() {
		return false
	}
	for _, p := range reserved {
		if p.Contains(ip) {
			return false
		}
	}
	return true
}

var reserved = func() []netip.Prefix {
	var out []netip.Prefix
	for _, s := range []string{"0.0.0.0/8", "100.64.0.0/10", "192.0.0.0/24", "192.0.2.0/24", "198.18.0.0/15", "198.51.100.0/24",
		"203.0.113.0/24", "240.0.0.0/4", "255.255.255.255/32", "64:ff9b:1::/48", "100::/64", "2001::/23", "2001:db8::/32", "2002::/16", "3fff::/20"} {
		out = append(out, netip.MustParsePrefix(s))
	}
	return out
}()

// DB — база MMDB, открытая при старте. Читается только поле country.iso_code — страна, где
// используется адрес; registered_country (страна регистрации сети) не подставляется: она может
// отличаться от фактической страны и тем самым расширить доступ.
type DB struct {
	r    *maxminddb.Reader
	Type string // metadata database_type, например DBIP-Country-Lite
}

// ErrBadDB — файл не похож на базу стран.
var ErrBadDB = errors.New("geoip: файл не является базой стран MMDB")

// Open открывает и полностью проверяет базу (Reader.Verify). Ошибка — приложение не стартует:
// настроенная, но испорченная база не должна молча превращаться в «страна неизвестна».
func Open(path string) (*DB, error) {
	r, err := maxminddb.Open(path)
	if err != nil {
		return nil, fmt.Errorf("geoip: открыть базу: %w", err)
	}
	if err := r.Verify(); err != nil {
		_ = r.Close()
		return nil, fmt.Errorf("geoip: проверка базы: %w", err)
	}
	t := r.Metadata.DatabaseType
	lt := strings.ToLower(t)
	if r.Metadata.IPVersion != 6 || !(strings.Contains(lt, "country") || strings.Contains(lt, "city")) {
		_ = r.Close()
		return nil, fmt.Errorf("%w (тип %q, IPv%d)", ErrBadDB, t, r.Metadata.IPVersion)
	}
	return &DB{r: r, Type: t}, nil
}

// Built — дата сборки базы (из метаданных), чтобы видеть устаревшую базу в логе старта.
func (d *DB) Built() time.Time { return d.r.Metadata.BuildTime() }

// Close закрывает базу (после остановки сервера).
func (d *DB) Close() error { return d.r.Close() }

// Country — код страны или "" для служебных адресов, отсутствующей записи и любой ошибки.
func (d *DB) Country(ip netip.Addr) string {
	if d == nil || d.r == nil || !Public(ip) {
		return ""
	}
	var code string
	if err := d.r.Lookup(ip.Unmap()).DecodePath(&code, "country", "iso_code"); err != nil {
		return ""
	}
	return Code(code)
}

// DBIP — база от DB-IP: по лицензии CC BY 4.0 на страницах, использующих результат, нужна ссылка
// на db-ip.com (ADR 0022).
func (d *DB) DBIP() bool { return d != nil && strings.HasPrefix(strings.ToUpper(d.Type), "DBIP") }

// Allowed — правило ADR 0022 для одной записи прав: WW — всегда; иначе только известная страна из списка.
// Запись с нераспознаваемым форматом не разрешает ничего.
func Allowed(territories, country string) bool {
	if territories == "WW" {
		return true
	}
	country = Code(country)
	if country == "" {
		return false
	}
	for _, t := range strings.Split(territories, ",") {
		if t == country {
			return true
		}
	}
	return false
}
