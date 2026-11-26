// Package frame — кадры тайтла (ADR 0073): проверка по сигнатуре JPEG/PNG/WebP,
// лимиты размера, перекодирование в WebP 16:9 (до 1280×720) и уменьшенную копию,
// без переноса метаданных.
package frame

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"io"
	"net/http"
	"os"
	"regexp"
	"strings"

	vpxwebp "github.com/gen2brain/vpx/webp"
	"golang.org/x/image/draw"
	"golang.org/x/image/webp"
)

const (
	MaxBytes  = 5 << 20
	MaxPixels = 16_000_000
	MaxSide   = 8000
	MinSide   = 200
	OutW      = 1280
	OutH      = 720
	ThumbW    = 426
	ThumbH    = 240
	Quality   = 80
	Ext       = ".webp"
	ThumbSuf  = "-thumb"
	MaxFrames = 8
	MaxAlt    = 200
)

var (
	ErrFormat   = errors.New("frame: нужен JPEG, PNG или WebP")
	ErrTooLarge = errors.New("frame: слишком большой файл или изображение")
	ErrTooSmall = errors.New("frame: изображение меньше 200 px по стороне")
	ErrBusy     = errors.New("frame: обрабатывается другой кадр")
	ErrFull     = errors.New("frame: уже 8 кадров")
	ErrDemo     = errors.New("frame: для демо-карточек кадры не добавляются")
	ErrNoRights = errors.New("frame: нет публичных прав")
)

// KeyRe — ключ кадра (имя файла <ключ>.webp / <ключ>-thumb.webp).
var KeyRe = regexp.MustCompile(`^[0-9a-f]{32}$`)

var sem = make(chan struct{}, 1)

// Result — полноразмерный кадр и уменьшенная копия после Process.
type Result struct {
	Full  []byte
	Thumb []byte
}

// Process читает не больше MaxBytes, определяет формат по сигнатуре, обрезает в 16:9
// (без увеличения) в пределах 1280×720 и кодирует WebP плюс уменьшенную копию 426×240.
func Process(r io.Reader) (Result, error) {
	select {
	case sem <- struct{}{}:
		defer func() { <-sem }()
	default:
		return Result{}, ErrBusy
	}
	data, err := io.ReadAll(io.LimitReader(r, MaxBytes+1))
	if err != nil {
		return Result{}, err
	}
	if len(data) > MaxBytes {
		return Result{}, ErrTooLarge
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
		return Result{}, ErrFormat
	}
	cfg, err := cfgFn(bytes.NewReader(data))
	if err != nil {
		return Result{}, ErrFormat
	}
	if cfg.Width > MaxSide || cfg.Height > MaxSide || cfg.Width*cfg.Height > MaxPixels {
		return Result{}, ErrTooLarge
	}
	if cfg.Width < MinSide || cfg.Height < MinSide {
		return Result{}, ErrTooSmall
	}
	src, err := decFn(bytes.NewReader(data))
	if err != nil {
		return Result{}, ErrFormat
	}
	cropped := crop16x9(src)
	full := scaleToFit(cropped, OutW, OutH)
	thumb := scaleTo(full, ThumbW, ThumbH)
	fb, err := encode(full)
	if err != nil {
		return Result{}, err
	}
	tb, err := encode(thumb)
	if err != nil {
		return Result{}, err
	}
	return Result{Full: fb, Thumb: tb}, nil
}

func crop16x9(src image.Image) image.Image {
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	if w <= 0 || h <= 0 {
		return src
	}
	// наибольшее окно 16:9 внутри исходника (cover): tw*9 == th*16.
	tw, th := exactCover16x9(w, h)
	x0 := b.Min.X + (w-tw)/2
	y0 := b.Min.Y + (h-th)/2
	type subImager interface {
		SubImage(r image.Rectangle) image.Image
	}
	r := image.Rect(x0, y0, x0+tw, y0+th)
	if s, ok := src.(subImager); ok {
		return s.SubImage(r)
	}
	dst := image.NewRGBA(image.Rect(0, 0, tw, th))
	draw.Draw(dst, dst.Bounds(), src, image.Pt(x0, y0), draw.Src)
	return dst
}

func exactCover16x9(w, h int) (int, int) {
	var tw, th int
	if w*9 >= h*16 { // шире или ровно — ограничиваем по высоте
		th = h / 9 * 9
		tw = th / 9 * 16
	} else { // выше — ограничиваем по ширине
		tw = w / 16 * 16
		th = tw / 16 * 9
	}
	if tw < 1 {
		tw = 1
	}
	if th < 1 {
		th = 1
	}
	return tw, th
}

func scaleTo(src image.Image, tw, th int) *image.RGBA {
	if tw < 1 {
		tw = 1
	}
	if th < 1 {
		th = 1
	}
	dst := image.NewRGBA(image.Rect(0, 0, tw, th))
	draw.Draw(dst, dst.Bounds(), image.NewUniform(color.White), image.Point{}, draw.Src)
	draw.CatmullRom.Scale(dst, dst.Bounds(), src, src.Bounds(), draw.Over, nil)
	return dst
}

func scaleToFit(src image.Image, maxW, maxH int) *image.RGBA {
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	if w > maxW || h > maxH {
		if w*maxH > h*maxW {
			h, w = h*maxW/w, maxW
		} else {
			w, h = w*maxH/h, maxH
		}
	}
	w, h = max(w, 1), max(h, 1)
	dst := image.NewRGBA(image.Rect(0, 0, w, h))
	draw.Draw(dst, dst.Bounds(), image.NewUniform(color.White), image.Point{}, draw.Src)
	draw.CatmullRom.Scale(dst, dst.Bounds(), src, b, draw.Over, nil)
	return dst
}

func encode(img image.Image) ([]byte, error) {
	var out bytes.Buffer
	if err := vpxwebp.Encode(&out, img, vpxwebp.EncodeOptions{Quality: Quality, Method: 4, Threads: 1}); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

// Store — каталог кадров (APP_FRAME_UPLOAD_DIR) через os.Root.
type Store struct {
	Root *os.Root
}

// Open открывает каталог (должен существовать и быть доступен на запись).
func Open(dir string) (*Store, error) {
	r, err := os.OpenRoot(dir)
	if err != nil {
		return nil, fmt.Errorf("frame: каталог загрузок: %w", err)
	}
	return &Store{Root: r}, nil
}

func newKey() (string, error) {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

func (s *Store) writeAtomic(name string, data []byte) error {
	tmp := ".tmp-" + name
	f, err := s.Root.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o640)
	if err != nil {
		return err
	}
	_, err = f.Write(data)
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = s.Root.Rename(tmp, name)
	}
	if err != nil {
		_ = s.Root.Remove(tmp)
	}
	return err
}

// Save пишет полный кадр и уменьшенную копию под новым ключом.
func (s *Store) Save(full, thumb []byte) (string, error) {
	key, err := newKey()
	if err != nil {
		return "", err
	}
	if err := s.writeAtomic(key+Ext, full); err != nil {
		return "", err
	}
	if err := s.writeAtomic(key+ThumbSuf+Ext, thumb); err != nil {
		_ = s.Root.Remove(key + Ext)
		return "", err
	}
	return key, nil
}

// Remove удаляет полный кадр и уменьшенную копию (отсутствующий файл — не ошибка).
func (s *Store) Remove(key string) error {
	if !KeyRe.MatchString(key) {
		return nil
	}
	for _, name := range []string{key + Ext, key + ThumbSuf + Ext} {
		if err := s.Root.Remove(name); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	return nil
}

// SanitizeAlt — короткий текст для alt (без управляющих символов).
func SanitizeAlt(s string) (string, error) {
	var b []rune
	for _, r := range s {
		switch {
		case r == '\n' || r == '\r' || r == '\t':
			if len(b) > 0 && b[len(b)-1] != ' ' {
				b = append(b, ' ')
			}
		case r < 32 || r == 127:
			return "", errors.New("frame: недопустимые символы в подписи")
		default:
			b = append(b, r)
		}
	}
	out := strings.TrimSpace(string(b))
	if len([]rune(out)) > MaxAlt {
		return "", errors.New("frame: подпись длиннее 200 символов")
	}
	return out, nil
}
