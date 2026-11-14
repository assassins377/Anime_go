package viewer

import (
	"testing"
	"time"
)

func TestFinished(t *testing.T) {
	for _, tc := range []struct {
		pos, dur int
		want     bool
	}{
		{0, 100, false},
		{89, 100, false},
		{90, 100, true},
		{100, 100, true},
		{1296, 1440, true}, // ровно 90%
		{1295, 1440, false},
		{10, 0, false},
		{0, 0, false},
	} {
		if got := Finished(tc.pos, tc.dur); got != tc.want {
			t.Errorf("Finished(%d,%d)=%v, ждали %v", tc.pos, tc.dur, got, tc.want)
		}
	}
}

func TestPickTitleContinue(t *testing.T) {
	t0 := time.Unix(1000, 0)
	t1 := time.Unix(2000, 0)
	ep := func(id int64, n, pos, dur int, at time.Time, has bool) EpisodeProgress {
		return EpisodeProgress{EpisodeID: id, Number: n, Position: pos, Duration: dur, Updated: at, Has: has}
	}
	rows := []EpisodeProgress{
		ep(1, 1, 0, 0, time.Time{}, false),
		ep(2, 2, 0, 0, time.Time{}, false),
	}
	if got := PickTitleContinue(rows); got.Show || got.Found {
		t.Fatalf("пусто: %+v", got)
	}

	mid := []EpisodeProgress{
		ep(1, 1, 120, 1000, t0, true),
		ep(2, 2, 0, 0, time.Time{}, false),
	}
	got := PickTitleContinue(mid)
	if !got.Show || !got.Found || got.Number != 1 || got.Position != 120 {
		t.Fatalf("середина: %+v", got)
	}

	// Последний по updated_at, даже если номер меньше.
	laterFirst := []EpisodeProgress{
		ep(1, 1, 200, 1000, t1, true),
		ep(2, 2, 50, 1000, t0, true),
	}
	got = PickTitleContinue(laterFirst)
	if !got.Show || got.Number != 1 || got.Position != 200 {
		t.Fatalf("свежее — серия 1: %+v", got)
	}

	// ≥90% и есть следующая — переходим на неё (с её позиции, если есть).
	doneNext := []EpisodeProgress{
		ep(1, 1, 900, 1000, t1, true),
		ep(2, 2, 40, 1000, t0, true),
	}
	got = PickTitleContinue(doneNext)
	if !got.Show || got.Number != 2 || got.Position != 40 || !got.Found {
		t.Fatalf("следующая со своей позицией: %+v", got)
	}

	doneEmptyNext := []EpisodeProgress{
		ep(1, 1, 900, 1000, t0, true),
		ep(2, 2, 0, 0, time.Time{}, false),
	}
	got = PickTitleContinue(doneEmptyNext)
	if !got.Show || got.Number != 2 || got.Position != 0 {
		t.Fatalf("следующая с начала: %+v", got)
	}

	// Последняя серия досмотрена — кнопки нет, прогресс есть (очистка).
	lastDone := []EpisodeProgress{
		ep(1, 1, 100, 1000, t0, true),
		ep(2, 2, 950, 1000, t1, true),
	}
	got = PickTitleContinue(lastDone)
	if got.Show || !got.Found {
		t.Fatalf("последняя досмотрена: %+v", got)
	}

	// 89% — остаёмся на серии, даже если близко к порогу ResumeAt.
	almost := []EpisodeProgress{ep(1, 1, 89, 100, t0, true)}
	got = PickTitleContinue(almost)
	if !got.Show || got.Number != 1 {
		t.Fatalf("89%%: %+v", got)
	}
	// ResumeAt: 89 > 100-30, позиция для плеера — 0.
	if got.Position != 0 {
		t.Fatalf("ResumeAt у 89/100: %d", got.Position)
	}
}
