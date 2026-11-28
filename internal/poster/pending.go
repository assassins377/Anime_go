package poster

// Файлы аватаров на премодерации (ADR 0076): лежат в подкаталоге pending/ каталога аватаров.
// Публичная выдача /media/avatars/* принимает только имена без «/», поэтому pending/<ключ>.webp по
// публичному URL недоступен; отдаёт его только маршрут персонала. Одобрение — атомарный rename в корень каталога.

import (
	"errors"
	"io/fs"
	"os"
	"path"
	"regexp"
	"time"
)

// PendingDir — подкаталог файлов на проверке.
const PendingDir = "pending"

func pendingName(key string) string { return path.Join(PendingDir, key+Ext) }

// EnsurePending создаёт pending/ (повторный вызов — не ошибка).
func (s *Store) EnsurePending() error {
	if err := s.Root.Mkdir(PendingDir, 0o750); err != nil && !errors.Is(err, fs.ErrExist) {
		return err
	}
	return nil
}

// SavePending записывает файл атомарно в pending/ под новым случайным ключом.
func (s *Store) SavePending(img []byte) (string, error) {
	if err := s.EnsurePending(); err != nil {
		return "", err
	}
	key, err := newKey()
	if err != nil {
		return "", err
	}
	tmp := path.Join(PendingDir, ".tmp-"+key)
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
		err = s.Root.Rename(tmp, pendingName(key))
	}
	if err != nil {
		_ = s.Root.Remove(tmp)
		return "", err
	}
	return key, nil
}

// OpenPending открывает файл на проверке; os.ErrNotExist — его нет или ключ недопустим.
func (s *Store) OpenPending(key string) (*os.File, error) {
	if !KeyRe.MatchString(key) {
		return nil, os.ErrNotExist
	}
	return s.Root.Open(pendingName(key))
}

// PromotePending переносит pending/<ключ>.webp в корень (публикует). Если файла на проверке уже нет,
// но опубликованный есть (повтор после сбоя) — не ошибка; иначе os.ErrNotExist.
func (s *Store) PromotePending(key string) error {
	if !KeyRe.MatchString(key) {
		return os.ErrNotExist
	}
	err := s.Root.Rename(pendingName(key), key+Ext)
	if err == nil {
		return nil
	}
	if errors.Is(err, fs.ErrNotExist) {
		if _, serr := s.Root.Stat(key + Ext); serr == nil {
			return nil
		}
		return os.ErrNotExist
	}
	return err
}

// DemotePending возвращает опубликованный файл на проверку (откат PromotePending при сбое БД).
func (s *Store) DemotePending(key string) error {
	if !KeyRe.MatchString(key) {
		return nil
	}
	if err := s.EnsurePending(); err != nil {
		return err
	}
	err := s.Root.Rename(key+Ext, pendingName(key))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

// RemovePending удаляет файл на проверке (отсутствующий — не ошибка).
func (s *Store) RemovePending(key string) error {
	if !KeyRe.MatchString(key) {
		return nil
	}
	if err := s.Root.Remove(pendingName(key)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

// pendingFileRe — только имена в pending/: готовый <ключ>.webp или недописанный .tmp-<ключ>.
// Посторонние имена, каталоги и симлинки не трогаются (ADR 0079).
var pendingFileRe = regexp.MustCompile(`^(?:([0-9a-f]{32})\.webp|\.tmp-([0-9a-f]{32}))$`)

// StalePending — файлы в pending/ старше minAge (запас против гонки с идущей загрузкой:
// файл пишется до транзакции в БД). Только обычные файлы внутри pending/; симлинки и
// путь с «..» сюда не попадают (os.Root). Нет каталога — пустой список, не ошибка.
func (s *Store) StalePending(minAge time.Duration, now time.Time) ([]Candidate, error) {
	d, err := s.Root.Open(PendingDir)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	defer d.Close()
	es, err := d.ReadDir(-1)
	if err != nil {
		return nil, err
	}
	var out []Candidate
	for _, e := range es {
		m := pendingFileRe.FindStringSubmatch(e.Name())
		if m == nil || !e.Type().IsRegular() {
			continue
		}
		fi, err := e.Info()
		if err != nil || now.Sub(fi.ModTime()) < minAge {
			continue
		}
		out = append(out, Candidate{Name: e.Name(), Key: m[1]})
	}
	return out, nil
}

// RemovePendingFile удаляет файл, ранее возвращённый StalePending (только имя в pending/, без пути).
func (s *Store) RemovePendingFile(name string) error {
	if !pendingFileRe.MatchString(name) || path.Base(name) != name {
		return errors.New("poster: недопустимое имя файла заявки")
	}
	if err := s.Root.Remove(path.Join(PendingDir, name)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}
