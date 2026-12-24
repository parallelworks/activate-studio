//go:build !windows

package platform

import (
	"os"
	"syscall"
)

// homeOwner is the user id that owns home, where it is a folder.
func homeOwner(home string) (int, bool) {
	fi, err := os.Stat(home)
	if err != nil || !fi.IsDir() {
		return 0, false
	}
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		return 0, false
	}
	return int(st.Uid), true
}
