package view

import (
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
