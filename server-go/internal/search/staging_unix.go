//go:build unix

package search

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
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

// exportDirSafe refuses dir, or any folder above it up to the filesystem
// mount point, that another account can write in: one who can write the
// folder dir is in could rename it after it is checked, and gufi_query opens
// the paths it is given by name, so it would write in theirs. A sticky folder
// (/tmp, for one) is allowed: another account cannot rename this account's
// entries there. dir may be a link, and is then checked by what it resolves
// to; the folders above both the link and its target are checked. Only
// permission bits are read, not ACLs: a macOS ACL that grants write while the
// mode stays 0755 is not seen.
func exportDirSafe(dir string) error {
	real, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return err
	}
	st, err := os.Stat(real)
	if err != nil {
		return err
	}
	if !exportDirOwned(st) {
		return fmt.Errorf("%s is not a folder no other account can write in, so an export there cannot be kept", dir)
	}
	// The path as given, for a link on it another account could swap, and the
	// path it resolves to, for the folders above the link's target.
	for _, p := range []string{filepath.Clean(dir), real} {
		if err := safeAncestors(p); err != nil {
			return err
		}
	}
	return nil
}

// safeAncestors walks the folders above path up to the filesystem mount point
// and refuses one another account can write in unless it is sticky. The mount
// point's own entry is not checked: a mounted folder cannot be renamed.
func safeAncestors(path string) error {
	cur := path
	for {
		parent := filepath.Dir(cur)
		if parent == cur {
			return nil
		}
		curSt, err := os.Stat(cur)
		if err != nil {
			return err
		}
		parentSt, err := os.Stat(parent)
		if err != nil {
			return err
		}
		same, err := sameFS(curSt, parentSt)
		if err != nil {
			return err
		}
		if !same {
			// cur is a mount point, whose entry is pinned while mounted, or a
			// link to another filesystem, whose own folder still counts.
			li, err := os.Lstat(cur)
			if err != nil {
				return err
			}
			if li.Mode()&os.ModeSymlink == 0 {
				return nil
			}
		}
		if err := ancestorRenameSafe(path, parent, cur, parentSt); err != nil {
			return err
		}
		cur = parent
	}
}

// ancestorRenameSafe says another account cannot rename entry, a child of
// parent: parent is not writable by group or other, or it is sticky and entry
// is this account's or root's, the entries a sticky folder refuses another
// account to rename.
func ancestorRenameSafe(exportDir, parent, entry string, parentSt fs.FileInfo) error {
	if parentSt.Mode().Perm()&0o022 == 0 {
		return nil
	}
	if parentSt.Mode()&os.ModeSticky == 0 {
		return fmt.Errorf("%s is writable by other accounts, so an export in %s cannot be kept: another account could rename the export folder", parent, exportDir)
	}
	li, err := os.Lstat(entry)
	if err != nil {
		return err
	}
	sys, ok := li.Sys().(*syscall.Stat_t)
	if !ok {
		return fmt.Errorf("the owner of %s cannot be read", entry)
	}
	if uid := uint32(os.Geteuid()); sys.Uid != uid && sys.Uid != 0 {
		return fmt.Errorf("%s, in %s, belongs to another account, which can rename it there, so an export in %s cannot be kept", entry, parent, exportDir)
	}
	return nil
}

// sameFS says a and b are on one filesystem, telling a mount point from the
// folder it is mounted in.
func sameFS(a, b fs.FileInfo) (bool, error) {
	sa, ok := a.Sys().(*syscall.Stat_t)
	if !ok {
		return false, fmt.Errorf("the permissions of %s cannot be read", a.Name())
	}
	sb, ok := b.Sys().(*syscall.Stat_t)
	if !ok {
		return false, fmt.Errorf("the permissions of %s cannot be read", b.Name())
	}
	return sa.Dev == sb.Dev, nil
}
