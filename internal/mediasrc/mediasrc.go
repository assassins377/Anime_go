// Package mediasrc — хранилище исходного видео эпизодов (ADR 0011): каталог <APP_MEDIA_DIR>/sources,
// файлы <32 hex случайных> без расширения, контейнер определяется по сигнатуре, а не по имени.
// Запись — только bin/admin media-import (root); media-worker читает, веб-приложение доступа не имеет.
package mediasrc

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
)

// Контейнеры (совпадают с CHECK в media_sources.container).
const (
	MP4      = "mp4"      // ISO BMFF: MP4, MOV, M4V — «ftyp» в байтах 4–8
	Matroska = "matroska" // EBML: MKV, WebM — 1A 45 DF A3
)

// Пределы размера файла.
const (
	MinBytes     int64 = 1 << 20
	MaxBytesCap  int64 = 64 << 30
	DefaultBytes int64 = 8 << 30
)

var (
	// ErrFormat — файл не похож на MP4/MOV или Matroska/WebM.
	ErrFormat = errors.New("mediasrc: неподдерживаемый формат (нужен MP4/MOV или MKV/WebM)")
	// ErrSize — размер вне пределов.
	ErrSize = errors.New("mediasrc: размер файла вне пределов")
	// KeyRe — ключ хранения.
	KeyRe = regexp.MustCompile(`^[0-9a-f]{32}$`)
)

// Detect определяет контейнер по первым байтам.
func Detect(head []byte) (string, error) {
	switch {
	case len(head) >= 12 && string(head[4:8]) == "ftyp":
		return MP4, nil
	case len(head) >= 4 && head[0] == 0x1A && head[1] == 0x45 && head[2] == 0xDF && head[3] == 0xA3:
		return Matroska, nil
	}
	return "", ErrFormat
}

// NewKey — случайный ключ хранения.
func NewKey() (string, error) {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

// Store — каталог исходников. Все операции через os.Root: имена вне каталога недоступны.
type Store struct {
	Dir  string
	Root *os.Root
	// GID — группа файлов (goanime-media); -1 — не менять.
	GID int
}

// Open открывает (и при необходимости создаёт) каталог исходников.
func Open(dir string, gid int) (*Store, error) {
	if dir == "" {
		return nil, errors.New("mediasrc: каталог не задан")
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(abs, 0o750); err != nil {
		return nil, err
	}
	r, err := os.OpenRoot(abs)
	if err != nil {
		return nil, err
	}
	return &Store{Dir: abs, Root: r, GID: gid}, nil
}

// Path — абсолютный путь файла по ключу (для ffprobe/ffmpeg в воркере).
func (s *Store) Path(key string) (string, error) {
	if !KeyRe.MatchString(key) {
		return "", errors.New("mediasrc: неверный ключ")
	}
	return filepath.Join(s.Dir, key), nil
}

// Imported — результат Import.
type Imported struct {
	Key       string
	Size      int64
	Container string
}

// Import копирует файл src в хранилище под новым ключом: сначала проверка размера и сигнатуры,
// затем временный файл → fsync → права 0640 и группа → rename. maxBytes — верхний предел.
func (s *Store) Import(src string, maxBytes int64) (Imported, error) {
	f, err := os.Open(src)
	if err != nil {
		return Imported{}, err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return Imported{}, err
	}
	if !fi.Mode().IsRegular() {
		return Imported{}, fmt.Errorf("mediasrc: %w: не обычный файл", ErrFormat)
	}
	if fi.Size() < MinBytes || fi.Size() > maxBytes {
		return Imported{}, ErrSize
	}
	head := make([]byte, 12)
	if _, err := io.ReadFull(f, head); err != nil {
		return Imported{}, ErrFormat
	}
	container, err := Detect(head)
	if err != nil {
		return Imported{}, err
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return Imported{}, err
	}
	key, err := NewKey()
	if err != nil {
		return Imported{}, err
	}
	tmp := ".tmp-" + key
	out, err := s.Root.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return Imported{}, err
	}
	ok := false
	defer func() {
		if !ok {
			_ = out.Close()
			_ = s.Root.Remove(tmp)
		}
	}()
	// Копируется не больше заявленного размера + 1 байт: файл, выросший во время копирования, — отказ.
	n, err := io.Copy(out, io.LimitReader(f, fi.Size()+1))
	if err != nil {
		return Imported{}, err
	}
	if n != fi.Size() {
		return Imported{}, fmt.Errorf("mediasrc: файл изменился во время копирования")
	}
	if err := out.Sync(); err != nil {
		return Imported{}, err
	}
	if s.GID >= 0 {
		if err := out.Chown(-1, s.GID); err != nil {
			return Imported{}, err
		}
	}
	if err := out.Chmod(0o640); err != nil {
		return Imported{}, err
	}
	if err := out.Close(); err != nil {
		return Imported{}, err
	}
	if err := s.Root.Rename(tmp, key); err != nil {
		return Imported{}, err
	}
	ok = true
	return Imported{Key: key, Size: n, Container: container}, nil
}

// Remove удаляет исходник (отсутствующий — не ошибка).
func (s *Store) Remove(key string) error {
	if !KeyRe.MatchString(key) {
		return nil
	}
	if err := s.Root.Remove(key); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}
