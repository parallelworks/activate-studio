//go:build darwin

package index

import (
	"os"
	"syscall"
)

func ctimeMs(st os.FileInfo) int64 {
	if s, ok := st.Sys().(*syscall.Stat_t); ok {
		return int64(s.Ctimespec.Sec)*1000 + int64(s.Ctimespec.Nsec)/1e6
	}
	return 0
}

// stampOf is a file's inode and change time, to the nanosecond.
func stampOf(st os.FileInfo) (ino uint64, ctime int64, ok bool) {
	if s, ok := st.Sys().(*syscall.Stat_t); ok {
		return s.Ino, s.Ctimespec.Nano(), true
	}
	return 0, 0, false
}
