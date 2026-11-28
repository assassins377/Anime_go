package poster

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func openTmp(t *testing.T) (*Store, string) {
	t.Helper()
	dir := t.TempDir()
	st, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	return st, dir
}

func TestPendingStoreSaveAndPromote(t *testing.T) {
	st, dir := openTmp(t)
	key, err := st.SavePending([]byte("RIFFdata"))
	if err != nil || !KeyRe.MatchString(key) {
		t.Fatalf("SavePending: %q %v", key, err)
	}
	p := filepath.Join(dir, PendingDir, key+Ext)
	if _, err := os.Stat(p); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, key+Ext)); err == nil {
		t.Fatal("файл заявки не должен лежать в корне")
	}
	if es, _ := os.ReadDir(filepath.Join(dir, PendingDir)); len(es) != 1 {
		t.Fatalf("временные файлы остались: %v", es)
	}
	fi, _ := os.Stat(p)
	if fi.Mode().Perm() != 0o640 {
		t.Fatalf("права файла: %v", fi.Mode().Perm())
	}
	f, err := st.OpenPending(key)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(f)
	f.Close()
	if string(b) != "RIFFdata" {
		t.Fatalf("содержимое: %q", b)
	}
	if err := st.PromotePending(key); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, key+Ext)); err != nil {
		t.Fatal("опубликованного файла нет")
	}
	if _, err := st.OpenPending(key); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("после публикации заявки быть не должно: %v", err)
	}
	// Повтор безопасен (сбой между rename и БД).
	if err := st.PromotePending(key); err != nil {
		t.Fatalf("повтор: %v", err)
	}
	// Откат возвращает файл на проверку.
	if err := st.DemotePending(key); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, key+Ext)); err == nil {
		t.Fatal("файл остался опубликованным после отката")
	}
	if f, err := st.OpenPending(key); err != nil {
		t.Fatal(err)
	} else {
		f.Close()
	}
}

func TestPendingStoreRejectsBadKeysAndMissing(t *testing.T) {
	st, dir := openTmp(t)
	for _, k := range []string{"", "../x", "pending/" + strings.Repeat("a", 32), strings.Repeat("A", 32), strings.Repeat("a", 31)} {
		if _, err := st.OpenPending(k); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("OpenPending(%q): %v", k, err)
		}
		if err := st.PromotePending(k); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("PromotePending(%q): %v", k, err)
		}
		if err := st.RemovePending(k); err != nil {
			t.Errorf("RemovePending(%q): %v", k, err)
		}
	}
	if err := st.PromotePending(strings.Repeat("a", 32)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("нет файла: %v", err)
	}
	// Снаружи каталога ничего не появилось.
	if _, err := os.Stat(filepath.Join(filepath.Dir(dir), strings.Repeat("a", 32)+Ext)); err == nil {
		t.Fatal("файл вне каталога")
	}
}

func TestPendingStoreRemove(t *testing.T) {
	st, dir := openTmp(t)
	key, err := st.SavePending([]byte("x"))
	if err != nil {
		t.Fatal(err)
	}
	if err := st.RemovePending(key); err != nil {
		t.Fatal(err)
	}
	if err := st.RemovePending(key); err != nil {
		t.Fatalf("повторное удаление: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, PendingDir, key+Ext)); err == nil {
		t.Fatal("файл не удалён")
	}
	// Публичное удаление Remove не трогает pending/.
	k2, _ := st.SavePending([]byte("y"))
	if err := st.Remove(k2); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, PendingDir, k2+Ext)); err != nil {
		t.Fatal("Remove не должен удалять файлы заявок")
	}
}

func TestPendingDirNotListedByStale(t *testing.T) {
	st, _ := openTmp(t)
	if _, err := st.SavePending([]byte("z")); err != nil {
		t.Fatal(err)
	}
	cs, err := st.Stale(0, timeFar())
	if err != nil || len(cs) != 0 {
		t.Fatalf("Stale видит pending/: %v %v", cs, err)
	}
}

func timeFar() time.Time { return time.Now().Add(24 * time.Hour) }
