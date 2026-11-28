package poster

// Файлы аватаров на премодерации (ADR 0076): лежат в подкаталоге pending/ каталога аватаров.
// Публичная выдача /media/avatars/* принимает только имена без «/», поэтому pending/<ключ>.webp по
// публичному URL недоступен; отдаёт его только маршрут персонала. Одобрение — атомарный rename в корень каталога.

import (
	"errors"
	"io/fs"
	"os"
	"path"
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
