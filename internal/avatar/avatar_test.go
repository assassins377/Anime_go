package avatar

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"strings"
	"testing"

	"golang.org/x/image/webp"
)

func pngOf(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.Set(x, y, color.RGBA{R: 200, G: 40, B: 40, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestProcessSquareWebP(t *testing.T) {
	out, err := Process(bytes.NewReader(pngOf(t, 400, 200)))
	if err != nil {
		t.Fatal(err)
	}
	if len(out) == 0 {
		t.Fatal("пустой вывод")
	}
	if bytes.Contains(out, []byte("Exif")) || bytes.Contains(out, []byte("ICC")) || bytes.Contains(out, []byte("XMP")) {
		t.Fatal("метаданные не должны попадать в WebP")
	}
	cfg, err := webpConfig(out)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Width != Out || cfg.Height != Out {
		t.Fatalf("размер %dx%d, ждали %d", cfg.Width, cfg.Height, Out)
	}
}

func TestProcessRejects(t *testing.T) {
	if _, err := Process(bytes.NewReader([]byte("not an image"))); err != ErrFormat {
		t.Fatalf("мусор: %v", err)
	}
	if _, err := Process(bytes.NewReader(pngOf(t, 16, 16))); err != ErrTooSmall {
		t.Fatalf("мелкое: %v", err)
	}
	if _, err := Process(bytes.NewReader(bytes.Repeat([]byte("x"), MaxBytes+2))); err != ErrTooLarge && err != ErrFormat {
		t.Fatalf("большой файл: %v", err)
	}
}

func TestProcessBusy(t *testing.T) {
	sem <- struct{}{}
	defer func() { <-sem }()
	if _, err := Process(bytes.NewReader(pngOf(t, 64, 64))); err != ErrBusy {
		t.Fatalf("ждали ErrBusy, получили %v", err)
	}
}

func webpConfig(b []byte) (image.Config, error) {
	return webp.DecodeConfig(bytes.NewReader(b))
}

func TestProcessErrorStrings(t *testing.T) {
	for _, err := range []error{ErrFormat, ErrTooLarge, ErrTooSmall, ErrBusy} {
		if !strings.Contains(err.Error(), "avatar:") {
			t.Errorf("%v", err)
		}
	}
}
