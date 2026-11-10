package main

import (
	"errors"
	"fmt"
	"net/netip"
	"os"
	"strings"

	"goanime/internal/geoip"
)

// geoip-check <файл.mmdb> [ip[=CC] ...] — открыть и проверить локальную базу MMDB (ADR 0022).
// Без БД и без сети: Reader.Verify, тип Country/City, контрольные lookups.
// Адрес зрителя никуда не отправляется. Паролей в выводе нет.
func geoipCheck(args []string) error {
	if len(args) < 1 {
		return errors.New("usage: admin geoip-check <файл.mmdb> [ip[=CC] ...]")
	}
	db, err := geoip.Open(args[0])
	if err != nil {
		return err
	}
	defer db.Close()
	built := "unknown"
	if t := db.Built(); !t.IsZero() {
		built = t.Format("2006-01-02")
	}
	fmt.Printf("type=%s built=%s dbip=%v\n", db.Type, built, db.DBIP())
	var failed int
	for _, a := range args[1:] {
		ipStr, want, hasWant := strings.Cut(a, "=")
		addr, err := netip.ParseAddr(ipStr)
		if err != nil {
			return fmt.Errorf("geoip-check: адрес %q: %w", ipStr, err)
		}
		got := db.Country(addr)
		shown := got
		if shown == "" {
			shown = "-"
		}
		fmt.Printf("%s %s\n", ipStr, shown)
		if hasWant && got != strings.ToUpper(want) {
			fmt.Fprintf(os.Stderr, "geoip-check: %s: получили %q, ждали %q\n", ipStr, got, strings.ToUpper(want))
			failed++
			continue
		}
		if !hasWant && geoip.Public(addr) && got == "" {
			fmt.Fprintf(os.Stderr, "geoip-check: %s: страна не найдена\n", ipStr)
			failed++
		}
	}
	if failed > 0 {
		return fmt.Errorf("geoip-check: не совпали %d адрес(а)", failed)
	}
	return nil
}
