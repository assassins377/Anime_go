package view

import (
	"os"
	"path/filepath"
	"testing"
)

func TestCoverFallbackAndPosters(t *testing.T) {
	defer func() { posters = nil }()
	if n, err := LoadPosters(""); err != nil || n != 0 || Cover(3, "frieren") != CoverURL(3) {
		t.Fatalf("без каталога — заглушка: %d %v %s", n, err, Cover(3, "frieren"))
	}
	if _, err := LoadPosters(filepath.Join(t.TempDir(), "nope")); err == nil || Cover(3, "frieren") != CoverURL(3) {
		t.Fatal("несуществующий каталог: ошибка и заглушка")
	}
	dir := t.TempDir()
	for _, f := range []string{"frieren.webp", "Bad Name.webp", "notes.txt", "../x.webp"} {
		_ = os.WriteFile(filepath.Join(dir, filepath.Base(f)), []byte("x"), 0o644)
	}
	if n, err := LoadPosters(dir); err != nil || n != 2 { // frieren и x
		t.Fatalf("%d %v", n, err)
	}
	if got := Cover(3, "frieren"); got != "/media/posters/frieren.webp" {
		t.Fatal(got)
	}
	if got := Cover(5, "death-note"); got != CoverURL(5) {
		t.Fatalf("нет файла — заглушка: %s", got)
	}
}

func TestStatusClass(t *testing.T) {
	for in, want := range map[string]string{"completed": "status status--completed", "ongoing": "status status--ongoing", "x\"y": "status", "": "status"} {
		if got := StatusClass(in); got != want {
			t.Errorf("%q: %q", in, got)
		}
	}
}
