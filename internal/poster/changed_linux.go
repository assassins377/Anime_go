//go:build linux

package poster

import (
	"io/fs"
	"syscall"
	"time"
)

// lastChange — позднее из mtime и ctime: rename (одобрение аватара, ADR 0076) сохраняет mtime,
// но обновляет ctime, поэтому только что одобренный старый файл не считается «старым».
func lastChange(fi fs.FileInfo) time.Time {
	t := fi.ModTime()
	if st, ok := fi.Sys().(*syscall.Stat_t); ok {
		if c := time.Unix(st.Ctim.Sec, st.Ctim.Nsec); c.After(t) {
			return c
		}
	}
	return t
}
