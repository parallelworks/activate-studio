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
