package main

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"

	"golang.org/x/image/webp"

	"goanime/internal/poster"
)

// webpSelftest — перекодирование тестовой картинки в WebP тем же кодом, что загрузка постера и аватара,
// без БД и файлов. Нужна для проверки песочницы systemd (MemoryDenyWriteExecute, SystemCallFilter;
// аудит 2026-11-23, С1): deploy/server/verify-hardening.sh запускает её с ограничениями goanime.service.
func webpSelftest() error {
	img := image.NewRGBA(image.Rect(0, 0, 600, 900))
	for y := 0; y < 900; y++ {
		for x := 0; x < 600; x++ {
			img.Set(x, y, color.RGBA{R: uint8(x * 255 / 600), G: uint8(y * 255 / 900), B: 128, A: 255})
		}
	}
	var src bytes.Buffer
	if err := png.Encode(&src, img); err != nil {
		return err
	}
	out, err := poster.Process(&src)
	if err != nil {
		return fmt.Errorf("webp-selftest: перекодирование: %w", err)
	}
	if len(out) < 12 || string(out[:4]) != "RIFF" || string(out[8:12]) != "WEBP" {
		return errors.New("webp-selftest: результат не WebP")
	}
	cfg, err := webp.DecodeConfig(bytes.NewReader(out))
	if err != nil {
		return fmt.Errorf("webp-selftest: чтение результата: %w", err)
	}
	fmt.Printf("webp-selftest: ok (%d байт, %dx%d)\n", len(out), cfg.Width, cfg.Height)
	return nil
}
