//go:build unix

package extdb

import (
	"os"
	"syscall"
)

// ownerOf is a file's owner and group.
func ownerOf(fi os.FileInfo) (uid, gid int64, ok bool) {
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		return 0, 0, false
	}
	return int64(st.Uid), int64(st.Gid), true
}
