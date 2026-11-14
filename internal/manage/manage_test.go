package manage

import (
	"errors"
	"strings"
	"testing"
)

func TestAnimeValidate(t *testing.T) {
	ok := AnimeInput{Slug: " My-Show ", Title: " Тайтл ", Synopsis: "a\r\nb", Kind: "tv", Year: "2020", AgeRating: "18+", ReleaseStatus: "ongoing"}
	p, err := ok.validate(true)
	if err != nil || p.Slug != "my-show" || p.Title != "Тайтл" || p.Synopsis != "a\nb" || p.Year != 2020 {
		t.Fatalf("%+v %v", p, err)
	}
	cases := map[string]AnimeInput{
		"slug":           {Slug: "bad slug"},
		"title":          {Title: "a\x00b"},
		"synopsis":       {Synopsis: strings.Repeat("я", 5001)},
		"kind":           {Kind: "tv'--"},
		"year":           {Year: "1949"},
		"age_rating":     {AgeRating: "21+"},
		"release_status": {ReleaseStatus: "x"},
	}
	for field, mod := range cases {
		in := ok
		switch field {
		case "slug":
			in.Slug = mod.Slug
		case "title":
			in.Title = mod.Title
		case "synopsis":
			in.Synopsis = mod.Synopsis
		case "kind":
			in.Kind = mod.Kind
		case "year":
			in.Year = mod.Year
		case "age_rating":
			in.AgeRating = mod.AgeRating
		case "release_status":
			in.ReleaseStatus = mod.ReleaseStatus
		}
		_, err := in.validate(true)
		var bad Invalid
		if !errors.As(err, &bad) || bad[field] == "" || len(bad) != 1 {
			t.Errorf("%s: %v", field, err)
		}
	}
	// При правке слаг не проверяется (не меняется).
	in := ok
	in.Slug = "bad slug"
	if _, err := in.validate(false); err != nil {
		t.Fatal(err)
	}
	if _, err := (AnimeInput{Title: strings.Repeat("я", 256), Kind: "ova", Year: "2100", AgeRating: "16+", ReleaseStatus: "cancelled"}).validate(false); err != nil {
		t.Fatalf("граница 256 символов: %v", err)
	}
}

func TestEpisodeValidate(t *testing.T) {
	if n, title, te, err := (EpisodeInput{Number: " 12 ", Title: " x "}).validate(); err != nil || n != 12 || title != "x" || te != "" {
		t.Fatal(n, title, err)
	}
	for _, in := range []EpisodeInput{{Number: "0"}, {Number: "10001"}, {Number: "1e3"}, {Number: "1", Title: strings.Repeat("a", 257)}, {Number: "1", Title: "a\nb"}} {
		if _, _, _, err := in.validate(); err == nil {
			t.Errorf("%+v принят", in)
		}
	}
}

func TestAltTitlesNormalize(t *testing.T) {
	got, ok := altTitles(" Sousou no Frieren \r\n\r\nFRIEREN\nsousou no frieren\nFrieren: Beyond Journey's End", "Frieren")
	if !ok || got != "Sousou no Frieren\nFrieren: Beyond Journey's End" {
		t.Fatalf("altTitles = %q, %v", got, ok)
	}
	for name, raw := range map[string]string{
		"tab":           "a\tb",
		"длинное":       strings.Repeat("я", 257),
		"слишком много": "1\n2\n3\n4\n5\n6\n7\n8\n9\n10\n11",
		"NUL":           "a\x00b",
	} {
		if _, ok := altTitles(raw, "T"); ok {
			t.Errorf("%s: ожидался отказ", name)
		}
	}
	if got, ok := altTitles("", "T"); !ok || got != "" {
		t.Errorf("пусто: %q %v", got, ok)
	}
}
