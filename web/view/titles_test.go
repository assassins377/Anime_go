package view

import (
	"context"
	"slices"
	"testing"
)

func TestEpisodeTitle(t *testing.T) {
	for in, want := range map[string]string{
		"Серия 3": "", "серия 12": "", "3 серия": "", "Эпизод 7": "", "Episode 2": "", "Фильм": "", " Серия 1. ": "",
		"Первый пепел": "Первый пепел", "Серия странных событий": "Серия странных событий", "Фильм ужасов": "Фильм ужасов", "": "",
	} {
		if got := EpisodeTitle(in); got != want {
			t.Errorf("EpisodeTitle(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestSplitAltTitles(t *testing.T) {
	if got := SplitAltTitles("Sousou no Frieren\n\n  Frieren: Beyond Journey's End \n"); !slices.Equal(got, []string{"Sousou no Frieren", "Frieren: Beyond Journey's End"}) {
		t.Errorf("SplitAltTitles = %q", got)
	}
	if got := SplitAltTitles(""); got != nil {
		t.Errorf("пустое поле: %q", got)
	}
}

func TestYearGroupsCount(t *testing.T) {
	h := Home{Years: []Facet{{Label: "2026", Count: 2}, {Label: "2021", Count: 1}, {Label: "2019", Count: 4}, {Label: "2011", Count: 3}, {Label: "1998", Count: 1}}}
	gs := h.YearGroups(context.Background())
	if len(gs) != 3 || gs[0].Label != "2020-е" || gs[0].Count != 3 || gs[1].Count != 7 || len(gs[1].Years) != 2 || gs[2].Label != "1990-е" {
		t.Fatalf("YearGroups = %+v", gs)
	}
}
