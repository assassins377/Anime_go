package democatalog

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"strings"
	"sync"

	"golang.org/x/image/font"
	"golang.org/x/image/font/opentype"
	"golang.org/x/image/math/fixed"

	_ "embed"
)

//go:embed fonts/LiberationSans-Bold.ttf
var liberationBold []byte

const (
	posterW = 600
	posterH = 900
)

var (
	faceOnce sync.Once
	faceLg   font.Face
	faceSm   font.Face
	faceErr  error
)

func loadFaces() error {
	faceOnce.Do(func() {
		f, err := opentype.Parse(liberationBold)
		if err != nil {
			faceErr = err
			return
		}
		faceLg, faceErr = opentype.NewFace(f, &opentype.FaceOptions{Size: 36, DPI: 72, Hinting: font.HintingFull})
		if faceErr != nil {
			return
		}
		faceSm, faceErr = opentype.NewFace(f, &opentype.FaceOptions{Size: 22, DPI: 72, Hinting: font.HintingFull})
	})
	return faceErr
}

// PosterPNG рисует заглушку 600×900: градиент, название, год и подпись «ДЕМО».
// Не использует официальные изображения. Результат нужно пропустить через poster.Process.
func PosterPNG(t Title) ([]byte, error) {
	if err := loadFaces(); err != nil {
		return nil, err
	}
	img := image.NewRGBA(image.Rect(0, 0, posterW, posterH))
	c1, c2 := palette(t.Slug)
	for y := 0; y < posterH; y++ {
		r := float64(y) / float64(posterH-1)
		col := mix(c1, c2, r)
		for x := 0; x < posterW; x++ {
			img.SetRGBA(x, y, col)
		}
	}
	// Верхняя плашка «ДЕМО».
	draw.Draw(img, image.Rect(0, 0, posterW, 88), &image.Uniform{C: color.RGBA{R: 120, G: 20, B: 24, A: 255}}, image.Point{}, draw.Src)
	drawCentered(img, faceLg, "ДЕМО", posterW/2, 58, color.White)
	// Название.
	lines := wrap(faceLg, t.Title, posterW-64)
	y := 200
	for _, ln := range lines {
		drawCentered(img, faceLg, ln, posterW/2, y, color.White)
		y += 48
	}
	if t.TitleEn != "" {
		y += 16
		for _, ln := range wrap(faceSm, t.TitleEn, posterW-64) {
			drawCentered(img, faceSm, ln, posterW/2, y, color.RGBA{R: 240, G: 240, B: 240, A: 255})
			y += 32
		}
	}
	drawCentered(img, faceSm, fmt.Sprintf("%d", t.Year), posterW/2, posterH-64, color.White)
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func palette(slug string) (color.RGBA, color.RGBA) {
	sum := sha256.Sum256([]byte(slug))
	a := color.RGBA{R: 30 + sum[0]/3, G: 40 + sum[1]/4, B: 70 + sum[2]/3, A: 255}
	b := color.RGBA{R: 80 + sum[3]/4, G: 30 + sum[4]/5, B: 50 + sum[5]/4, A: 255}
	return a, b
}

func mix(a, b color.RGBA, t float64) color.RGBA {
	if t < 0 {
		t = 0
	}
	if t > 1 {
		t = 1
	}
	return color.RGBA{
		R: uint8(float64(a.R)*(1-t) + float64(b.R)*t),
		G: uint8(float64(a.G)*(1-t) + float64(b.G)*t),
		B: uint8(float64(a.B)*(1-t) + float64(b.B)*t),
		A: 255,
	}
}

func wrap(face font.Face, s string, maxPx int) []string {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil
	}
	var lines []string
	var cur string
	for _, w := range strings.Fields(s) {
		cand := w
		if cur != "" {
			cand = cur + " " + w
		}
		if font.MeasureString(face, cand).Ceil() <= maxPx {
			cur = cand
			continue
		}
		if cur != "" {
			lines = append(lines, cur)
		}
		cur = w
	}
	if cur != "" {
		lines = append(lines, cur)
	}
	if len(lines) > 8 {
		lines = lines[:8]
	}
	return lines
}

func drawCentered(img *image.RGBA, face font.Face, s string, cx, cy int, col color.Color) {
	d := &font.Drawer{Dst: img, Src: image.NewUniform(col), Face: face}
	w := font.MeasureString(face, s).Ceil()
	d.Dot = fixed.P(cx-w/2, cy)
	d.DrawString(s)
}
