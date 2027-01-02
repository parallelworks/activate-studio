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

// uidOf is who owns a file, as the index has it, -1 where that is not known.
func uidOf(st os.FileInfo) int64 {
	if s, ok := st.Sys().(*syscall.Stat_t); ok {
		return int64(s.Uid)
	}
	return -1
}
