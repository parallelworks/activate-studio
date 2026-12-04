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

// exportDirOwned says st is a folder no other account can write in: it is
// this account's, and only this account has the write bit. The export folder
// itself may be readable, but another account able to write it could rename
// the staging folder away mid-export.
func exportDirOwned(st fs.FileInfo) bool {
	sys, ok := st.Sys().(*syscall.Stat_t)
	return ok && sys.Uid == uint32(os.Geteuid()) && st.Mode().Perm()&0o022 == 0
}
