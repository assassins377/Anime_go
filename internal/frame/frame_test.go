package frame

import (
	"bytes"
	"image"
	"image/png"
	"strings"
	"testing"

	"golang.org/x/image/webp"
)

func pngOf(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestProcess16x9AndThumb(t *testing.T) {
	out, err := Process(bytes.NewReader(pngOf(t, 1600, 900)))
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := webpConfig(out.Full)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Width != 1280 || cfg.Height != 720 {
		t.Fatalf("full %dx%d", cfg.Width, cfg.Height)
	}
	tc, err := webpConfig(out.Thumb)
	if err != nil {
		t.Fatal(err)
	}
	if tc.Width != 426 || tc.Height != 240 {
		t.Fatalf("thumb %dx%d", tc.Width, tc.Height)
	}
}

func TestProcessCropsTo16x9(t *testing.T) {
	out, err := Process(bytes.NewReader(pngOf(t, 1000, 1000)))
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := webpConfig(out.Full)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Width*9 != cfg.Height*16 {
		t.Fatalf("not 16:9: %dx%d", cfg.Width, cfg.Height)
	}
	if cfg.Width > 1280 || cfg.Height > 720 {
		t.Fatalf("exceeds max: %dx%d", cfg.Width, cfg.Height)
	}
}

func TestProcessRejects(t *testing.T) {
	if _, err := Process(bytes.NewReader([]byte("<svg></svg>"))); err != ErrFormat {
		t.Fatalf("svg: %v", err)
	}
	if _, err := Process(bytes.NewReader(pngOf(t, 50, 50))); err != ErrTooSmall {
		t.Fatalf("small: %v", err)
	}
	if _, err := Process(bytes.NewReader(append(pngOf(t, 300, 300), make([]byte, MaxBytes)...))); err != ErrTooLarge && err != ErrFormat {
		t.Fatalf("big: %v", err)
	}
}

func TestStoreSaveRemove(t *testing.T) {
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	out, err := Process(bytes.NewReader(pngOf(t, 640, 360)))
	if err != nil {
		t.Fatal(err)
	}
	key, err := s.Save(out.Full, out.Thumb)
	if err != nil || !KeyRe.MatchString(key) {
		t.Fatalf("save %q %v", key, err)
	}
	if _, err := s.Root.Open(key + Ext); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Root.Open(key + ThumbSuf + Ext); err != nil {
		t.Fatal(err)
	}
	if err := s.Remove(key); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Root.Open(key + Ext); err == nil {
		t.Fatal("full remains")
	}
}

func TestSanitizeAlt(t *testing.T) {
	s, err := SanitizeAlt("  кадр\nодин\t ")
	if err != nil || s != "кадр один" {
		t.Fatalf("%q %v", s, err)
	}
	if _, err := SanitizeAlt("a" + strings.Repeat("б", 200)); err == nil {
		t.Fatal("expected too long")
	}
	if _, err := SanitizeAlt("ok\x00no"); err == nil {
		t.Fatal("expected control")
	}
}

func webpConfig(b []byte) (image.Config, error) {
	return webp.DecodeConfig(bytes.NewReader(b))
}
