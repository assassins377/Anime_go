//go:build !linux

package poster

import (
	"io/fs"
	"time"
)

func lastChange(fi fs.FileInfo) time.Time { return fi.ModTime() }
