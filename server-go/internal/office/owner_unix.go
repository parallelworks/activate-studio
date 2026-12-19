//go:build !windows

package office

import (
	"os"
	"syscall"
)

// ours says whether a file is this account's.
func ours(st os.FileInfo) bool {
	s, ok := st.Sys().(*syscall.Stat_t)
	return ok && int(s.Uid) == os.Geteuid()
}
