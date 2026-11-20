// Package avatar — приём аватаров зрителя (ADR 0054): проверка по сигнатуре,
// ограничения размера и сторон, квадратное кадрирование, WebP без метаданных.
package avatar

import (
	"bytes"
	"errors"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"io"
	"net/http"

	vpxwebp "github.com/gen2brain/vpx/webp"
	"golang.org/x/image/draw"
	"golang.org/x/image/webp"
)

const (
	MaxBytes  = 2 << 20 // размер файла
	MaxPixels = 4_000_000
	MaxSide   = 2048
	MinSide   = 32
	Out       = 256
	Quality   = 80
	Ext       = ".webp"
)

var (
	ErrFormat   = errors.New("avatar: нужен JPEG, PNG или WebP")
	ErrTooLarge = errors.New("avatar: слишком большой файл или изображение")
	ErrTooSmall = errors.New("avatar: изображение меньше 32 px по стороне")
	ErrBusy     = errors.New("avatar: обрабатывается другой аватар")
)

// sem — одна обработка за раз (тот же сервер, что и постеры: 1 CPU, 2 ГБ).
var sem = make(chan struct{}, 1)

// Process читает не больше MaxBytes, определяет формат по сигнатуре (не по имени
// и Content-Type клиента), проверяет размеры, кадрирует в квадрат по центру,
// кодирует в WebP 256×256 без EXIF/ICC/XMP.
func Process(r io.Reader) ([]byte, error) {
	select {
	case sem <- struct{}{}:
		defer func() { <-sem }()
	default:
		return nil, ErrBusy
	}
	data, err := io.ReadAll(io.LimitReader(r, MaxBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > MaxBytes {
		return nil, ErrTooLarge
	}
	var cfgFn func(io.Reader) (image.Config, error)
	var decFn func(io.Reader) (image.Image, error)
	switch http.DetectContentType(data) {
	case "image/jpeg":
		cfgFn, decFn = jpeg.DecodeConfig, jpeg.Decode
	case "image/png":
		cfgFn, decFn = png.DecodeConfig, png.Decode
	case "image/webp":
		cfgFn, decFn = webp.DecodeConfig, webp.Decode
	default:
		return nil, ErrFormat
	}
	cfg, err := cfgFn(bytes.NewReader(data))
	if err != nil {
		return nil, ErrFormat
	}
	if cfg.Width > MaxSide || cfg.Height > MaxSide || cfg.Width*cfg.Height > MaxPixels {
		return nil, ErrTooLarge
	}
	if cfg.Width < MinSide || cfg.Height < MinSide {
		return nil, ErrTooSmall
	}
	src, err := decFn(bytes.NewReader(data))
	if err != nil {
		return nil, ErrFormat
	}
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	side := w
	if h < side {
		side = h
	}
	x := b.Min.X + (w-side)/2
	y := b.Min.Y + (h-side)/2
	crop := image.Rect(x, y, x+side, y+side)
	dst := image.NewRGBA(image.Rect(0, 0, Out, Out))
	draw.Draw(dst, dst.Bounds(), image.NewUniform(color.White), image.Point{}, draw.Src)
	draw.CatmullRom.Scale(dst, dst.Bounds(), src, crop, draw.Over, nil)
	var out bytes.Buffer
	if err := vpxwebp.Encode(&out, dst, vpxwebp.EncodeOptions{Quality: Quality, Method: 4, Threads: 1}); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}
