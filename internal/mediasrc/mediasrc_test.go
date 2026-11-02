package mediasrc

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestDetect(t *testing.T) {
	for name, c := range map[string]struct {
		head string
		want string
	}{
		"mp4":  {"\x00\x00\x00\x18ftypisom\x00\x00", MP4},
		"mov":  {"\x00\x00\x00\x14ftypqt  \x00\x00", MP4},
		"mkv":  {"\x1a\x45\xdf\xa3\x9f\x42\x86\x81\x01\x42\xf7\x81", Matroska},
		"html": {"<!doctype html><p>", ""},
		"m3u8": {"#EXTM3U\n#EXT-X-", ""},
		"tiny": {"ftyp", ""},
	} {
		got, err := Detect([]byte(c.head))
		if got != c.want || (c.want == "") != errors.Is(err, ErrFormat) {
			t.Errorf("%s: %q %v", name, got, err)
		}
	}
}

func TestImportRejectsAndCleansUp(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "sources"), -1)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	small := filepath.Join(dir, "small")
	_ = os.WriteFile(small, []byte("\x00\x00\x00\x18ftypisom"), 0o600)
	if _, err := s.Import(small, DefaultBytes); !errors.Is(err, ErrSize) {
		t.Errorf("маленький файл: %v", err)
	}
	if _, err := s.Import(dir, DefaultBytes); err == nil {
		t.Error("каталог принят как файл")
	}
	link := filepath.Join(dir, "link")
	big := make([]byte, MinBytes)
	copy(big, "\x00\x00\x00\x18ftypisom")
	_ = os.WriteFile(filepath.Join(dir, "ok"), big, 0o600)
	_ = os.Symlink(filepath.Join(dir, "ok"), link)
	im, err := s.Import(link, DefaultBytes) // ссылку на обычный файл копируем как файл
	if err != nil || im.Container != MP4 || !KeyRe.MatchString(im.Key) {
		t.Fatalf("импорт: %+v %v", im, err)
	}
	es, _ := os.ReadDir(s.Dir)
	if len(es) != 1 || es[0].Name() != im.Key {
		t.Fatalf("в хранилище: %v", es)
	}
	if p, err := s.Path("../etc/passwd"); err == nil {
		t.Errorf("Path принял %q", p)
	}
	if err := s.Remove(im.Key); err != nil {
		t.Fatal(err)
	}
}
