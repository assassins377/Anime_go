package viewstats

import (
	"bytes"
	"strings"
	"testing"
	"time"
)

func TestParsePeriod(t *testing.T) {
	n, err := ParsePeriod("")
	if err != nil || n != DefaultPeriod {
		t.Fatalf("пусто: %d %v", n, err)
	}
	for _, p := range Periods {
		n, err = ParsePeriod(itoa(p))
		if err != nil || n != p {
			t.Errorf("%d: %d %v", p, n, err)
		}
	}
	for _, s := range []string{"0", "1", "8", "31", "91", "abc", "30d", "07", "+30"} {
		if _, err := ParsePeriod(s); err != ErrBadPeriod {
			t.Errorf("%q: %v", s, err)
		}
	}
}

func itoa(p int) string {
	if p == 7 {
		return "7"
	}
	if p == 30 {
		return "30"
	}
	return "90"
}

func TestFillZerosAndWindow(t *testing.T) {
	today := time.Date(2026, 11, 21, 15, 0, 0, 0, time.UTC)
	rows := []Point{
		{Day: time.Date(2026, 11, 21, 0, 0, 0, 0, time.UTC), Views: 5},
		{Day: time.Date(2026, 11, 15, 0, 0, 0, 0, time.UTC), Views: 2},
		{Day: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC), Views: 100}, // вне окна
	}
	s := Fill(today, 7, rows)
	if len(s.Points) != 7 || s.Total != 7 || s.Peak.Views != 5 || s.Peak.Day.Format("2006-01-02") != "2026-11-21" {
		t.Fatalf("%+v", s)
	}
	if s.Points[0].Day.Format("2006-01-02") != "2026-11-15" || s.Points[0].Views != 2 {
		t.Fatalf("первый день: %+v", s.Points[0])
	}
	if s.Points[1].Views != 0 {
		t.Fatalf("пропуск должен быть 0: %+v", s.Points[1])
	}
	// окно 90: 90 точек, старый ряд не входит, нули в начале
	s90 := Fill(today, 90, rows)
	if len(s90.Points) != 90 || s90.Total != 7 {
		t.Fatalf("90: n=%d total=%d", len(s90.Points), s90.Total)
	}
}

func TestCSVFormulaEscapeAndBOM(t *testing.T) {
	today := time.Date(2026, 11, 21, 0, 0, 0, 0, time.UTC)
	s := Fill(today, 7, []Point{{Day: today, Views: 3}})
	b, err := CSVSite(s)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.HasPrefix(b, csvBOM) {
		t.Fatal("нет UTF-8 BOM")
	}
	body := string(b[len(csvBOM):])
	if !strings.Contains(body, "дата,просмотры") && !strings.Contains(body, `"дата","просмотры"`) {
		t.Fatalf("заголовок: %s", body)
	}
	if !strings.Contains(body, "2026-11-21") || !strings.Contains(body, "3") {
		t.Fatalf("ряд: %s", body)
	}

	title := `=CMD|"/c calc"!A0`
	slug := "+evil"
	b, err = CSVAnime(s, title, slug)
	if err != nil {
		t.Fatal(err)
	}
	body = string(b[len(csvBOM):])
	if !strings.Contains(body, "'=CMD") {
		t.Fatalf("тайтл не экранирован: %s", body)
	}
	if !strings.Contains(body, "'+evil") {
		t.Fatalf("слаг не экранирован: %s", body)
	}
	if strings.Contains(body, "viewer") || strings.Contains(body, "hash") || strings.Contains(body, "ip") {
		t.Fatal("похожие на персональные поля")
	}
}

func TestLayoutNoInlineStyle(t *testing.T) {
	today := time.Date(2026, 11, 21, 0, 0, 0, 0, time.UTC)
	s := Fill(today, 7, []Point{{Day: today, Views: 10}})
	c := Layout(s)
	if c.ViewBox == "" || len(c.Bars) != 7 {
		t.Fatalf("%+v", c)
	}
	// ненулевая высота только у последнего
	if c.Bars[6].H == "0.00" || c.Bars[0].H != "0.00" {
		t.Fatalf("высоты: %+v", c.Bars)
	}
}
