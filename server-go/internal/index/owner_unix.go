//go:build !windows

package index

import (
	"os"
	"syscall"
)

// matchOwner gives dst want's owner and group.
func matchOwner(dst string, want os.FileInfo) error {
	w, ok := want.Sys().(*syscall.Stat_t)
	if !ok {
		return nil
	}
	st, err := os.Stat(dst)
	if err != nil {
		return err
	}
	if d, ok := st.Sys().(*syscall.Stat_t); ok && d.Uid == w.Uid && d.Gid == w.Gid {
		return nil
	}
	return os.Chown(dst, int(w.Uid), int(w.Gid))
}
