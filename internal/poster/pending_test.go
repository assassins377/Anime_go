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

func TestStalePendingOrphansAndGrace(t *testing.T) {
	st, dir := openTmp(t)
	if err := st.EnsurePending(); err != nil {
		t.Fatal(err)
	}
	pend := filepath.Join(dir, PendingDir)
	live, orphan, fresh, tmp, junk := strings.Repeat("a", 32), strings.Repeat("b", 32), strings.Repeat("c", 32), strings.Repeat("d", 32), strings.Repeat("e", 32)
	old := time.Now().Add(-25 * time.Hour)
	now := time.Now()
	write := func(name string, mt time.Time) {
		t.Helper()
		p := filepath.Join(pend, name)
		if err := os.WriteFile(p, []byte("img"), 0o640); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(p, mt, mt); err != nil {
			t.Fatal(err)
		}
	}
	write(live+".webp", old)
	write(orphan+".webp", old)
	write(fresh+".webp", now)
	write(".tmp-"+tmp, old)
	write("keep.txt", old)
	write(junk+".jpg", old) // в pending только webp
	// Одобренный файл в корне с тем же именем, что у сироты, трогать нельзя.
	if err := os.WriteFile(filepath.Join(dir, orphan+".webp"), []byte("approved"), 0o640); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(filepath.Join(dir, orphan+".webp"), old, old); err != nil {
		t.Fatal(err)
	}

	cs, err := st.StalePending(24*time.Hour, now)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, c := range cs {
		got[c.Name] = c.Key
	}
	if got[orphan+".webp"] != orphan || got[".tmp-"+tmp] != "" {
		t.Fatalf("ожидали сироту и .tmp: %v", got)
	}
	for _, no := range []string{fresh + ".webp", "keep.txt", junk + ".jpg"} {
		if _, ok := got[no]; ok {
			t.Errorf("лишний %s", no)
		}
	}
	// live остаётся в кандидатах (возраст подходит) — отсев по строке БД делает вызывающий.
	if got[live+".webp"] != live {
		t.Fatalf("живой ключ должен быть в кандидатах (отсев в CLI): %v", got)
	}

	if err := st.RemovePendingFile(orphan + ".webp"); err != nil {
		t.Fatal(err)
	}
	if err := st.RemovePendingFile(".tmp-" + tmp); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(pend, orphan+".webp")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("сирота не удалена")
	}
	if _, err := os.Stat(filepath.Join(dir, orphan+".webp")); err != nil {
		t.Fatal("одобренный файл в корне удалён")
	}
	if err := st.RemovePendingFile("../" + orphan + ".webp"); err == nil {
		t.Fatal("путь с .. должен быть отвергнут")
	}
	if err := st.RemovePendingFile(PendingDir + "/" + orphan + ".webp"); err == nil {
		t.Fatal("путь с каталогом должен быть отвергнут")
	}
}

func TestStalePendingIgnoresSymlink(t *testing.T) {
	st, dir := openTmp(t)
	if err := st.EnsurePending(); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(dir, "target.webp")
	if err := os.WriteFile(target, []byte("secret"), 0o640); err != nil {
		t.Fatal(err)
	}
	key := strings.Repeat("f", 32)
	link := filepath.Join(dir, PendingDir, key+".webp")
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-25 * time.Hour)
	if err := os.Chtimes(link, old, old); err != nil {
		// chtimes на симлинке может менять цель; цель не должна пострадать от GC.
		_ = err
	}
	cs, err := st.StalePending(24*time.Hour, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range cs {
		if c.Name == key+".webp" {
			t.Fatalf("симлинк попал в кандидаты: %v", cs)
		}
	}
	if _, err := os.Lstat(link); err != nil {
		t.Fatal("симлинк исчез")
	}
	if b, err := os.ReadFile(target); err != nil || string(b) != "secret" {
		t.Fatalf("цель симлинка повреждена: %q %v", b, err)
	}
}

func TestStalePendingMissingDir(t *testing.T) {
	st, _ := openTmp(t)
	cs, err := st.StalePending(0, timeFar())
	if err != nil || len(cs) != 0 {
		t.Fatalf("нет pending/: %v %v", cs, err)
	}
}
