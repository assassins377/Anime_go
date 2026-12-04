//go:build linux

package poster

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestStaleChangedRename — файл со старым mtime, только что переименованный в корень (одобрение
// аватара), не попадает в StaleChanged, хотя Stale его видит: rename обновляет ctime.
func TestStaleChangedRename(t *testing.T) {
	dir := t.TempDir()
	st, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Root.Close()
	key := strings.Repeat("a", 32)
	src := filepath.Join(dir, "src.bin")
	if err := os.WriteFile(src, []byte("x"), 0o640); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-48 * time.Hour)
	if err := os.Chtimes(src, old, old); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(src, filepath.Join(dir, key+".webp")); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	if c, err := st.Stale(24*time.Hour, now); err != nil || len(c) != 1 {
		t.Fatalf("Stale: %v %v", c, err)
	}
	if c, err := st.StaleChanged(24*time.Hour, now); err != nil || len(c) != 0 {
		t.Fatalf("StaleChanged: %v %v", c, err)
	}
	if c, err := st.StaleChanged(24*time.Hour, now.Add(25*time.Hour)); err != nil || len(c) != 1 || c[0].Key != key {
		t.Fatalf("StaleChanged через сутки: %v %v", c, err)
	}
}
