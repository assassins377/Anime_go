package poster

import (
	"bytes"
	"encoding/binary"
	"errors"
	"hash/crc32"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func pngOf(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	img.Set(0, 0, color.NRGBA{255, 0, 0, 0}) // прозрачный пиксель
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// bombPNG — заголовок PNG с огромными размерами (тело не нужно: отказ до декодирования).
func bombPNG(t *testing.T, w, h uint32) []byte {
	b := pngOf(t, 1, 1)
	binary.BigEndian.PutUint32(b[16:], w)
	binary.BigEndian.PutUint32(b[20:], h)
	binary.BigEndian.PutUint32(b[29:], crc32.ChecksumIEEE(b[12:29]))
	return b
}

func TestProcess(t *testing.T) {
	out, err := Process(bytes.NewReader(pngOf(t, 1000, 1000)))
	if err != nil {
		t.Fatal(err)
	}
	cfg, f, err := image.DecodeConfig(bytes.NewReader(out))
	if err != nil || f != "webp" || cfg.Width != 600 || cfg.Height != 600 || string(out[8:12]) != "WEBP" {
		t.Fatalf("%v %s %+v", err, f, cfg)
	}
	// Маленькие не увеличиваются.
	out, _ = Process(bytes.NewReader(pngOf(t, 300, 200)))
	if cfg, _, _ := image.DecodeConfig(bytes.NewReader(out)); cfg.Width != 300 || cfg.Height != 200 {
		t.Fatalf("%+v", cfg)
	}
	// JPEG с EXIF (APP1): метаданные не переносятся.
	var j bytes.Buffer
	_ = jpeg.Encode(&j, image.NewRGBA(image.Rect(0, 0, 400, 600)), nil)
	exif := append([]byte{0xFF, 0xE1, 0, 0}, []byte("Exif\x00\x00GPS-SECRET-LOCATION")...)
	binary.BigEndian.PutUint16(exif[2:], uint16(len(exif)-2))
	withExif := append(append([]byte{0xFF, 0xD8}, exif...), j.Bytes()[2:]...)
	out, err = Process(bytes.NewReader(withExif))
	if err != nil || bytes.Contains(out, []byte("Exif")) || bytes.Contains(out, []byte("GPS-SECRET")) {
		t.Fatalf("EXIF: %v", err)
	}
	for name, c := range map[string]struct {
		data []byte
		want error
	}{
		"svg":       {[]byte(`<svg xmlns="http://www.w3.org/2000/svg"></svg>`), ErrFormat},
		"html":      {[]byte(`<html><script>alert(1)</script>`), ErrFormat},
		"gif":       {[]byte("GIF89a\x01\x00\x01\x00"), ErrFormat},
		"bad png":   {append([]byte("\x89PNG\r\n\x1a\n"), make([]byte, 100)...), ErrFormat},
		"truncated": {pngOf(t, 400, 400)[:200], ErrFormat},
		"bomb":      {bombPNG(t, 30000, 30000), ErrTooLarge},
		"wide":      {bombPNG(t, 20000, 300), ErrTooLarge},
		"small":     {pngOf(t, 100, 300), ErrTooSmall},
		"big file":  {append(pngOf(t, 300, 300), make([]byte, MaxBytes)...), ErrTooLarge},
	} {
		if _, err := Process(bytes.NewReader(c.data)); !errors.Is(err, c.want) {
			t.Errorf("%s: %v, ждали %v", name, err, c.want)
		}
	}
}

func TestProcessBusy(t *testing.T) {
	sem <- struct{}{}
	defer func() { <-sem }()
	if _, err := Process(bytes.NewReader(pngOf(t, 300, 300))); !errors.Is(err, ErrBusy) {
		t.Fatal(err)
	}
}

func TestStore(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	k1, err := s.Save([]byte("a"))
	if err != nil || !KeyRe.MatchString(k1) {
		t.Fatal(k1, err)
	}
	k2, _ := s.Save([]byte("b"))
	if k1 == k2 {
		t.Fatal("ключи совпали")
	}
	if b, _ := os.ReadFile(filepath.Join(dir, k1+".webp")); string(b) != "a" {
		t.Fatal("содержимое")
	}
	if err := s.Remove(k1); err != nil {
		t.Fatal(err)
	}
	if err := s.Remove(k1); err != nil {
		t.Fatal("повторное удаление", err)
	}
	if err := s.Remove("../../etc/passwd"); err != nil {
		t.Fatal(err)
	}
	ents, _ := os.ReadDir(dir)
	if len(ents) != 1 || ents[0].Name() != k2+".webp" {
		t.Fatalf("остались файлы: %v", ents)
	}
	if _, err := Open(filepath.Join(dir, "nope")); err == nil {
		t.Fatal("несуществующий каталог")
	}
}

func TestStale(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-48 * time.Hour)
	mk := func(name string, mt time.Time) {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte("x"), 0o640); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(p, mt, mt); err != nil {
			t.Fatal(err)
		}
	}
	k1, k2, k3 := "0123456789abcdef0123456789abcdef", "fedcba9876543210fedcba9876543210", "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	mk(k1+".jpg", old)
	mk(k2+".jpg", time.Now()) // свежий — в пределах запаса
	mk(".tmp-"+k3, old)
	mk("README.txt", old) // посторонний — не трогается
	if err := os.Mkdir(filepath.Join(dir, k3+".jpg"), 0o750); err != nil {
		t.Fatal(err)
	}
	c, err := s.Stale(24*time.Hour, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, x := range c {
		got[x.Name] = x.Key
	}
	if len(got) != 2 || got[k1+".jpg"] != k1 || got[".tmp-"+k3] != "" {
		t.Fatalf("Stale = %+v", c)
	}
	for _, x := range c {
		if err := s.RemoveFile(x.Name); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.RemoveFile("README.txt"); err == nil {
		t.Fatal("RemoveFile принял постороннее имя")
	}
	for _, n := range []string{k2 + ".jpg", "README.txt"} {
		if _, err := os.Stat(filepath.Join(dir, n)); err != nil {
			t.Fatalf("%s удалён: %v", n, err)
		}
	}
}

// TestTranscodeLegacy — старый <ключ>.jpg читается, переводится в WebP того же размера без EXIF,
// RemoveLegacy удаляет только .jpg; Transcode принимает только JPEG.
func TestTranscodeLegacy(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	key := strings.Repeat("c", 32)
	var j bytes.Buffer
	_ = jpeg.Encode(&j, image.NewRGBA(image.Rect(0, 0, 600, 900)), nil)
	exif := append([]byte{0xFF, 0xE1, 0, 0}, []byte("Exif\x00\x00GPS-SECRET")...)
	binary.BigEndian.PutUint16(exif[2:], uint16(len(exif)-2))
	legacy := append(append([]byte{0xFF, 0xD8}, exif...), j.Bytes()[2:]...)
	if err := os.WriteFile(filepath.Join(dir, key+".jpg"), legacy, 0o640); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ReadLegacy(strings.Repeat("d", 32)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("нет файла: %v", err)
	}
	data, err := s.ReadLegacy(key)
	if err != nil {
		t.Fatal(err)
	}
	out, err := Transcode(data)
	if err != nil {
		t.Fatal(err)
	}
	cfg, f, err := image.DecodeConfig(bytes.NewReader(out))
	if err != nil || f != "webp" || cfg.Width != 600 || cfg.Height != 900 || bytes.Contains(out, []byte("GPS-SECRET")) {
		t.Fatalf("%v %s %+v", err, f, cfg)
	}
	if _, err := Transcode(pngOf(t, 300, 300)); !errors.Is(err, ErrFormat) {
		t.Fatalf("PNG: %v", err)
	}
	_ = os.WriteFile(filepath.Join(dir, key+".webp"), out, 0o640)
	if err := s.RemoveLegacy(key); err != nil {
		t.Fatal(err)
	}
	ents, _ := os.ReadDir(dir)
	if len(ents) != 1 || ents[0].Name() != key+".webp" {
		t.Fatalf("%v", ents)
	}
}
