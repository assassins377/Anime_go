package server

import (
	"net/url"
	"testing"

	"goanime/internal/manage"
)

func TestParseQueueCursor(t *testing.T) {
	t.Parallel()
	ok := func(beforeS, afterS string, wantBefore, wantAfter int64) {
		t.Helper()
		b, a, err := parseQueueCursor(beforeS, afterS)
		if err != nil || b != wantBefore || a != wantAfter {
			t.Errorf("parseQueueCursor(%q, %q) = %d, %d, %v; want %d, %d, nil", beforeS, afterS, b, a, err, wantBefore, wantAfter)
		}
	}
	bad := func(beforeS, afterS string) {
		t.Helper()
		if _, _, err := parseQueueCursor(beforeS, afterS); err == nil {
			t.Errorf("parseQueueCursor(%q, %q): хотели ошибку", beforeS, afterS)
		}
	}
	ok("", "", 0, 0)
	ok("12", "", 12, 0)
	ok("", "7", 0, 7)
	bad("0", "")
	bad("-1", "")
	bad("abc", "")
	bad("1.5", "")
	bad("", "0")
	bad("", "-3")
	bad("", "xyz")
	bad("2", "3")
	// больше MaxInt64
	bad("9223372036854775808", "")
	bad("", "9223372036854775808")
}

func TestQueueListStatus(t *testing.T) {
	t.Parallel()
	if got := queueListStatus("", "open"); got != "open" {
		t.Errorf("пустой: %q", got)
	}
	if got := queueListStatus("all", "open"); got != "" {
		t.Errorf("all: %q", got)
	}
	if got := queueListStatus("resolved", "open"); got != "resolved" {
		t.Errorf("resolved: %q", got)
	}
}

func TestQueuePager(t *testing.T) {
	t.Parallel()
	q := url.Values{"status": {"open"}}
	const path = "/admin/reports"

	// Первая страница, неполная — без ссылок.
	prev, next := queuePager(path, q, 3, 10, 8, 0, 0)
	if prev != "" || next != "" {
		t.Errorf("неполная первая: prev=%q next=%q", prev, next)
	}

	// Первая страница, полная — только «Дальше».
	prev, next = queuePager(path, q, manage.PageSize, 100, 51, 0, 0)
	if prev != "" || next != "/admin/reports?before=51&status=open" {
		t.Errorf("полная первая: prev=%q next=%q", prev, next)
	}

	// Страница по before, полная — оба направления.
	prev, next = queuePager(path, q, manage.PageSize, 50, 1, 51, 0)
	if prev != "/admin/reports?after=50&status=open" || next != "/admin/reports?before=1&status=open" {
		t.Errorf("полная before: prev=%q next=%q", prev, next)
	}

	// Последняя страница (before, неполная) — только «Назад».
	prev, next = queuePager(path, q, 3, 10, 8, 11, 0)
	if prev != "/admin/reports?after=10&status=open" || next != "" {
		t.Errorf("хвост before: prev=%q next=%q", prev, next)
	}

	// Страница по after, полная — оба направления.
	prev, next = queuePager(path, q, manage.PageSize, 100, 51, 0, 50)
	if prev != "/admin/reports?after=100&status=open" || next != "/admin/reports?before=51&status=open" {
		t.Errorf("полная after: prev=%q next=%q", prev, next)
	}

	// Возврат на первую через after (неполная) — только «Дальше».
	prev, next = queuePager(path, q, 3, 10, 8, 0, 7)
	if prev != "" || next != "/admin/reports?before=8&status=open" {
		t.Errorf("голова after: prev=%q next=%q", prev, next)
	}
}
