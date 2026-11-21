package viewstats

import (
	"bytes"
	"encoding/csv"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// csvBOM — UTF-8 BOM, чтобы табличные редакторы верно открывали русские заголовки.
var csvBOM = []byte{0xEF, 0xBB, 0xBF}

// formulaPrefixes — первый значимый символ, с которого табличный редактор может начать формулу.
const formulaPrefixes = "=+-@\t\r"

// escapeCSV защищает ячейку от подстановки формулы и от запятых/кавычек (кавычки добавит csv.Writer).
func escapeCSV(s string) string {
	if s == "" {
		return s
	}
	r, _ := utf8.DecodeRuneInString(strings.TrimLeftFunc(s, unicode.IsSpace))
	if r != utf8.RuneError && strings.ContainsRune(formulaPrefixes, r) {
		return "'" + s
	}
	return s
}

// CSVSite — выгрузка итога по сайту: дата, просмотры.
func CSVSite(s Series) ([]byte, error) {
	return writeCSV([]string{"дата", "просмотры"}, func(rec func([]string) error) error {
		for _, p := range s.Points {
			if err := rec([]string{p.Day.Format("2006-01-02"), strconv.FormatInt(p.Views, 10)}); err != nil {
				return err
			}
		}
		return nil
	})
}

// CSVAnime — выгрузка по тайтлу: дата, тайтл, слаг, просмотры.
func CSVAnime(s Series, title, slug string) ([]byte, error) {
	return writeCSV([]string{"дата", "тайтл", "слаг", "просмотры"}, func(rec func([]string) error) error {
		for _, p := range s.Points {
			if err := rec([]string{p.Day.Format("2006-01-02"), title, slug, strconv.FormatInt(p.Views, 10)}); err != nil {
				return err
			}
		}
		return nil
	})
}

func writeCSV(header []string, body func(func([]string) error) error) ([]byte, error) {
	var buf bytes.Buffer
	buf.Write(csvBOM)
	w := csv.NewWriter(&buf)
	esc := func(row []string) error {
		out := make([]string, len(row))
		for i, c := range row {
			out[i] = escapeCSV(c)
		}
		return w.Write(out)
	}
	if err := esc(header); err != nil {
		return nil, err
	}
	if err := body(esc); err != nil {
		return nil, err
	}
	w.Flush()
	if err := w.Error(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}
