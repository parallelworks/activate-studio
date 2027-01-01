//go:build !windows

package index

import (
	"os"
	"syscall"
)

func inodeOf(_ string, st os.FileInfo) uint64 {
	if s, ok := st.Sys().(*syscall.Stat_t); ok {
		return uint64(s.Ino)
	}
	return 0
}

// devOf is the device a file is on.
func devOf(st os.FileInfo) (uint64, bool) {
	if s, ok := st.Sys().(*syscall.Stat_t); ok {
		return uint64(s.Dev), true //nolint:unconvert // int32 on darwin
	}
	return 0, false
}
