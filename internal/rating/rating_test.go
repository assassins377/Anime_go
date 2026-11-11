package rating

import (
	"testing"

	"goanime/web/view"
)

func TestSummaryThreshold(t *testing.T) {
	cases := []struct {
		s     Summary
		score string
	}{
		{Summary{}, ""},
		{Summary{Votes: MinShown - 1, Avg: 9}, ""}, // одна-две оценки не раскрываются средней
		{Summary{Votes: MinShown, Avg: 7}, "7.0"},
		{Summary{Votes: 128, Avg: 8.649}, "8.6"},
		{Summary{Votes: 10, Avg: 8.65}, "8.7"},
		{Summary{Votes: 5, Avg: 10}, "10.0"},
	}
	for _, c := range cases {
		if got := c.s.Score(); got != c.score {
			t.Errorf("%+v: %q, want %q", c.s, got, c.score)
		}
		if v := c.s.View(); v.Score != c.score || v.Votes != c.s.Votes {
			t.Errorf("View %+v", v)
		}
	}
}

func TestScaleMatchesView(t *testing.T) {
	if Min != 1 || Max != view.RatingMax || MinTop != view.RatingMinTop || MinShown > MinTop {
		t.Fatalf("шкала: %d–%d, показ от %d, топ от %d", Min, Max, MinShown, MinTop)
	}
}
