package store

import (
	"path/filepath"
	"syscall"
)

// FreeBytes is the disk space an unprivileged user could still use where dir
// is, or would be made. It is 0 if that can't be read.
func FreeBytes(dir string) int64 {
	var st syscall.Statfs_t
	for {
		if err := syscall.Statfs(dir, &st); err == nil {
			return int64(st.Bavail) * int64(st.Bsize)
		}
		if dir == filepath.Dir(dir) {
			return 0
		}
		dir = filepath.Dir(dir)
	}
}
