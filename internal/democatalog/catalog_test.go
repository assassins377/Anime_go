package democatalog

import (
	"bytes"
	"image"
	_ "image/png"
	"strings"
	"testing"

	"goanime/internal/poster"
	"goanime/web/view"
)

func TestTitles(t *testing.T) {
	if len(Titles) < 18 || len(Titles) > 22 {
		t.Fatalf("ожидали около 20 карточек, получили %d", len(Titles))
	}
	seen := map[string]bool{}
	years := map[int]int{}
	for i, tle := range Titles {
		if !strings.HasPrefix(tle.Slug, Prefix) || !view.IsDemoSlug(tle.Slug) {
			t.Errorf("%d: слаг %q", i, tle.Slug)
		}
		if seen[tle.Slug] {
			t.Errorf("дубль слага %s", tle.Slug)
		}
		seen[tle.Slug] = true
		if tle.Title == "" || tle.TitleEn == "" || tle.Source == "" {
			t.Errorf("%s: пустое название или источник", tle.Slug)
		}
		if !strings.HasPrefix(tle.Source, "https://") {
			t.Errorf("%s: источник не https: %s", tle.Slug, tle.Source)
		}
		if tle.Year != 2025 && tle.Year != 2026 {
			t.Errorf("%s: год %d", tle.Slug, tle.Year)
		}
		years[tle.Year]++
		if tle.Kind != "tv" && tle.Kind != "movie" && tle.Kind != "ona" && tle.Kind != "ova" {
			t.Errorf("%s: kind %s", tle.Slug, tle.Kind)
		}
		if tle.Release != "completed" && tle.Release != "ongoing" && tle.Release != "announced" {
			t.Errorf("%s: release %s", tle.Slug, tle.Release)
		}
		if !strings.HasPrefix(tle.Synopsis, "Демо.") {
			t.Errorf("%s: описание не начинается с «Демо.»", tle.Slug)
		}
		if strings.Contains(tle.Synopsis, "http://") || strings.Contains(tle.Synopsis, "https://") {
			t.Errorf("%s: в описании есть ссылка", tle.Slug)
		}
		if len([]rune(tle.Synopsis)) < 80 {
			t.Errorf("%s: описание короткое", tle.Slug)
		}
		if len(tle.Genres) == 0 {
			t.Errorf("%s: нет жанров", tle.Slug)
		}
		for _, g := range tle.Genres {
			if !knownGenre(g) {
				t.Errorf("%s: неизвестный жанр %s", tle.Slug, g)
			}
		}
	}
	if years[2025] == 0 || years[2026] == 0 {
		t.Fatalf("нужны и 2025, и 2026: %v", years)
	}
}

func knownGenre(slug string) bool {
	for _, g := range StandardGenres {
		if g.Slug == slug {
			return true
		}
	}
	return false
}

func TestIsDemoSlug(t *testing.T) {
	if !view.IsDemoSlug("demo-foo") || view.IsDemoSlug("test-title-1") || view.IsDemoSlug("demofoo") || view.IsDemoSlug("") {
		t.Fatal("IsDemoSlug")
	}
}

func TestPosterPNG(t *testing.T) {
	raw, err := PosterPNG(Titles[0])
	if err != nil {
		t.Fatal(err)
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(raw))
	if err != nil || cfg.Width != 600 || cfg.Height != 900 {
		t.Fatalf("размер: %v %+v", err, cfg)
	}
	out, err := poster.Process(bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	if len(out) < 1000 {
		t.Fatalf("webp слишком маленький: %d", len(out))
	}
}
