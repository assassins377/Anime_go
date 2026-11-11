package view

import "testing"

func TestVotesText(t *testing.T) {
	for n, want := range map[int]string{0: "0 оценок", 1: "1 оценка", 2: "2 оценки", 4: "4 оценки", 5: "5 оценок", 11: "11 оценок",
		12: "12 оценок", 14: "14 оценок", 21: "21 оценка", 22: "22 оценки", 111: "111 оценок", 128: "128 оценок", 1001: "1001 оценка"} {
		if got := VotesText(n); got != want {
			t.Errorf("%d: %q, want %q", n, got, want)
		}
	}
}

func TestRatingSummaryText(t *testing.T) {
	cases := []struct {
		r           RatingSummary
		text, label string
	}{
		{RatingSummary{}, "Нет оценок", "Нет оценок"},
		{RatingSummary{Votes: 2}, "Оценок пока мало", "Оценок пока мало"},
		{RatingSummary{Votes: 128, Score: "8.6"}, "8.6", "Оценка 8.6 из 10, 128 оценок"},
	}
	for _, c := range cases {
		if c.r.Text() != c.text || c.r.Label() != c.label {
			t.Errorf("%+v: %q / %q", c.r, c.r.Text(), c.r.Label())
		}
	}
}

func TestRatingOptions(t *testing.T) {
	o := RatingBlock{Mine: 3}.Options()
	if len(o) != RatingMax || o[0].Value != 1 || o[RatingMax-1].Value != RatingMax {
		t.Fatalf("%+v", o)
	}
	for i, x := range o {
		if x.On != (i < 3) || x.Mine != (i == 2) {
			t.Errorf("%d: %+v", i+1, x)
		}
	}
	for _, x := range (RatingBlock{}).Options() {
		if x.On || x.Mine {
			t.Fatalf("без своей оценки: %+v", x)
		}
	}
	if o[6].OptionLabel() != "Поставить 7 из 10" {
		t.Fatal(o[6].OptionLabel())
	}
}
