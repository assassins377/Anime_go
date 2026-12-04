// Package poster — приём постеров из админки (L2, этап 4, ADR 0008): проверка по сигнатуре и фактическому
// декодированию, ограничения размера и числа пикселей, перекодирование (метаданные EXIF/ICC/XMP
// не переносятся), перекодирование в WebP (lossy), случайное имя файла, хранение вне web root (отдаёт приложение за ageGate).
package poster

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
	"io/fs"
	"net/http"
	"os"
	"regexp"
	"time"

	vpxwebp "github.com/gen2brain/vpx/webp"
	"golang.org/x/image/draw"
	"golang.org/x/image/webp"
)

const (
	MaxBytes = 5 << 20 // размер файла
	// Замер на сервере (1 CPU, 2 ГБ): 24 Мпикс — ~1,5 с и до ~200 МБ аллокаций; лимит снижен до 16 Мпикс
	// (~64 МБ RGBA), с запасом для постера 600×900. Одновременно обрабатывается один файл.
	MaxPixels = 16_000_000 // ширина×высота исходника
	MaxSide   = 8000
	MinSide   = 200
	OutW      = 600 // постер вписывается в 600×900, меньшие не увеличиваются
	OutH      = 900
	Quality   = 80 // WebP lossy
	// Ext — формат хранения (ADR 0008): WebP; .jpg — наследие до перехода (только чтение и удаление).
	Ext       = ".webp"
	LegacyExt = ".jpg"
)

var (
	ErrFormat   = errors.New("poster: нужен JPEG, PNG или WebP")
	ErrTooLarge = errors.New("poster: слишком большой файл или изображение")
	ErrTooSmall = errors.New("poster: изображение меньше 200 px по стороне")
	ErrBusy     = errors.New("poster: обрабатывается другой постер")
)

// KeyRe — ключ постера (имя файла <ключ>.webp, наследие — <ключ>.jpg).
var KeyRe = regexp.MustCompile(`^[0-9a-f]{32}$`)

// sem — одна обработка за раз (сервер: 1 CPU, 2 ГБ RAM).
var sem = make(chan struct{}, 1)

// Process читает не больше MaxBytes, определяет формат по сигнатуре (не по имени и Content-Type клиента),
// проверяет размеры до полного декодирования, декодирует, уменьшает и кодирует в WebP.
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
	if w*OutH > h*OutW { // шире пропорции 2:3 — по ширине
		if w > OutW {
			h, w = h*OutW/w, OutW
		}
	} else if h > OutH {
		w, h = w*OutH/h, OutH
	}
	w, h = max(w, 1), max(h, 1)
	dst := image.NewRGBA(image.Rect(0, 0, w, h))
	draw.Draw(dst, dst.Bounds(), image.NewUniform(color.White), image.Point{}, draw.Src) // прозрачность → белый фон
	draw.CatmullRom.Scale(dst, dst.Bounds(), src, b, draw.Over, nil)
	return encode(dst)
}

// encode — WebP lossy без метаданных (EXIF/ICC/XMP не пишутся), в один поток (1 CPU).
func encode(img image.Image) ([]byte, error) {
	var out bytes.Buffer
	if err := vpxwebp.Encode(&out, img, vpxwebp.EncodeOptions{Quality: Quality, Method: 4, Threads: 1}); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

// Transcode — перевод старого постера (<ключ>.jpg, наш же вывод до 600×900) в WebP без масштабирования.
// Те же лимиты размера файла и пикселей; формат — только JPEG по сигнатуре.
func Transcode(data []byte) ([]byte, error) {
	select {
	case sem <- struct{}{}:
		defer func() { <-sem }()
	default:
		return nil, ErrBusy
	}
	if len(data) > MaxBytes {
		return nil, ErrTooLarge
	}
	if http.DetectContentType(data) != "image/jpeg" {
		return nil, ErrFormat
	}
	cfg, err := jpeg.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return nil, ErrFormat
	}
	if cfg.Width > MaxSide || cfg.Height > MaxSide || cfg.Width*cfg.Height > MaxPixels {
		return nil, ErrTooLarge
	}
	src, err := jpeg.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, ErrFormat
	}
	return encode(src)
}

// Store — каталог загруженных постеров (APP_POSTER_UPLOAD_DIR), доступ через os.Root.
type Store struct {
	Root *os.Root
}

// Open открывает каталог (должен существовать и быть доступен на запись).
func Open(dir string) (*Store, error) {
	r, err := os.OpenRoot(dir)
	if err != nil {
		return nil, fmt.Errorf("poster: каталог загрузок: %w", err)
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

// Save записывает файл атомарно (временный файл → fsync → rename) под новым случайным ключом.
func (s *Store) Save(img []byte) (string, error) {
	key, err := newKey()
	if err != nil {
		return "", err
	}
	tmp := ".tmp-" + key
	f, err := s.Root.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o640)
	if err != nil {
		return "", err
	}
	_, err = f.Write(img)
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = s.Root.Rename(tmp, key+Ext)
	}
	if err != nil {
		_ = s.Root.Remove(tmp)
		return "", err
	}
	return key, nil
}

// Remove удаляет файл постера в обоих форматах (отсутствующий — не ошибка).
func (s *Store) Remove(key string) error {
	if !KeyRe.MatchString(key) {
		return nil
	}
	for _, ext := range []string{Ext, LegacyExt} {
		if err := s.Root.Remove(key + ext); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	return nil
}

var fileRe = regexp.MustCompile(`^(?:([0-9a-f]{32})\.(?:webp|jpg)|\.tmp-([0-9a-f]{32}))$`)

// Candidate — файл хранилища: Key — ключ постера (пусто для недописанного .tmp-файла).
type Candidate struct {
	Name string
	Key  string
}

// Stale — файлы постеров и временные файлы старше minAge (запас против гонки с идущей загрузкой:
// файл пишется до транзакции в БД). Посторонние имена не трогаются.
func (s *Store) Stale(minAge time.Duration, now time.Time) ([]Candidate, error) {
	return s.stale(minAge, now, fs.FileInfo.ModTime)
}

// StaleChanged — как Stale, но возраст считается от последнего изменения inode (mtime или ctime):
// для аватаров, куда файл попадает переименованием из pending/ (avatars-gc, ADR 0085).
func (s *Store) StaleChanged(minAge time.Duration, now time.Time) ([]Candidate, error) {
	return s.stale(minAge, now, lastChange)
}

func (s *Store) stale(minAge time.Duration, now time.Time, age func(fs.FileInfo) time.Time) ([]Candidate, error) {
	d, err := s.Root.Open(".")
	if err != nil {
		return nil, err
	}
	defer d.Close()
	es, err := d.ReadDir(-1)
	if err != nil {
		return nil, err
	}
	var out []Candidate
	for _, e := range es {
		m := fileRe.FindStringSubmatch(e.Name())
		if m == nil || !e.Type().IsRegular() {
			continue
		}
		fi, err := e.Info()
		if err != nil || now.Sub(age(fi)) < minAge {
			continue
		}
		out = append(out, Candidate{Name: e.Name(), Key: m[1]})
	}
	return out, nil
}

// RemoveFile удаляет файл, ранее возвращённый Stale.
func (s *Store) RemoveFile(name string) error {
	if !fileRe.MatchString(name) {
		return errors.New("poster: недопустимое имя файла")
	}
	if err := s.Root.Remove(name); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

// ReadLegacy читает старый файл <ключ>.jpg; os.ErrNotExist — его нет.
func (s *Store) ReadLegacy(key string) ([]byte, error) {
	if !KeyRe.MatchString(key) {
		return nil, os.ErrNotExist
	}
	f, err := s.Root.Open(key + LegacyExt)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, MaxBytes+1))
	if err != nil {
		return nil, err
	}
	return b, nil
}

// RemoveLegacy удаляет только <ключ>.jpg (после успешного перевода в WebP).
func (s *Store) RemoveLegacy(key string) error {
	if !KeyRe.MatchString(key) {
		return nil
	}
	if err := s.Root.Remove(key + LegacyExt); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}
