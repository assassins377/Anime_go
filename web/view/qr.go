package view

import (
	"strconv"
	"strings"

	"rsc.io/qr"
)

// QR — QR-код как один SVG-path (рисуется сервером, без внешних сервисов и JS).
type QR struct {
	Size int    // модулей вместе с полем 4 модуля с каждой стороны
	Path string // атрибут d
}

// ViewBox — значение viewBox для svg.
func (q QR) ViewBox() string { return "0 0 " + strconv.Itoa(q.Size) + " " + strconv.Itoa(q.Size) }

// NewQR кодирует текст (уровень коррекции M).
func NewQR(text string) (QR, error) {
	c, err := qr.Encode(text, qr.M)
	if err != nil {
		return QR{}, err
	}
	const quiet = 4
	var b strings.Builder
	for y := 0; y < c.Size; y++ {
		for x := 0; x < c.Size; x++ {
			if c.Black(x, y) {
				b.WriteString("M" + strconv.Itoa(x+quiet) + " " + strconv.Itoa(y+quiet) + "h1v1h-1z")
			}
		}
	}
	return QR{Size: c.Size + 2*quiet, Path: b.String()}, nil
}
