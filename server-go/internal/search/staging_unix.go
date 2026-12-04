//go:build unix

package search

import (
	"io/fs"
	"os"
	"syscall"
)

// stagingOwnerOnly says st is a folder only this account can enter: it is
// this account's, and no other account has a permission bit on it. A folder
// another account made could be swapped on the way, and gufi_query opens the
// paths it is given by name as the Studio's account.
func stagingOwnerOnly(st fs.FileInfo) bool {
	sys, ok := st.Sys().(*syscall.Stat_t)
	return ok && sys.Uid == uint32(os.Geteuid()) && st.Mode().Perm()&0o077 == 0
}
