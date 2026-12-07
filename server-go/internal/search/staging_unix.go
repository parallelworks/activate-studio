//go:build unix

package search

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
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

// exportDirMine says st is this account's folder. Another account's folder
// is refused whatever its bits: its owner can make it writable at any time.
func exportDirMine(st fs.FileInfo) bool {
	sys, ok := st.Sys().(*syscall.Stat_t)
	return ok && sys.Uid == uint32(os.Geteuid())
}

// exportDirWritable says another account can write in st. An export folder
// that one can write in is allowed with a warning: one could rename the
// staging folder away mid-export.
func exportDirWritable(st fs.FileInfo) bool {
	return st.Mode().Perm()&0o022 != 0
}

// pathChecks are the filesystem calls the export path checks make. They are
// fields so tests can stand in for folders another account owns, mount points
// and links, none of which a test can make without root.
type pathChecks struct {
	stat     func(string) (fs.FileInfo, error)
	lstat    func(string) (fs.FileInfo, error)
	readlink func(string) (string, error)
	sameFS   func(a, b fs.FileInfo) (bool, error)
}

// unixChecks reads the running account's filesystem.
var unixChecks = pathChecks{
	stat:     os.Stat,
	lstat:    os.Lstat,
	readlink: os.Readlink,
	sameFS:   sameFS,
}

// maxLinkDepth stops a loop of links, as the system resolver does.
const maxLinkDepth = 40

// exportDirSafe checks dir and every folder above it up to the filesystem
// mount point and above it. It refuses a folder another account owns, since
// its owner can make it writable at any time and rename entries there; and it
// warns, naming the folder, about one other accounts can write in, since one
// could rename the export folder (or its staging folder) during an export.
// A sticky folder (/tmp, for one) is safe where the entry in it is this
// account's or root's: another account cannot rename it. dir may be a link,
// and is then checked by what it resolves to; every link met on the way, and
// the folders above both the path as written and its target, are checked.
// Only permission bits are read, not ACLs: a macOS ACL that grants write while
// the mode stays 0755 is not seen.
func exportDirSafe(dir string) (string, error) { return unixChecks.exportDirSafe(dir) }

func (c pathChecks) exportDirSafe(dir string) (string, error) {
	given := dir
	if !filepath.IsAbs(dir) {
		abs, err := filepath.Abs(dir)
		if err != nil {
			return "", err
		}
		dir = abs
	}
	real, warnings, err := c.resolve(given, dir, 0)
	if err != nil {
		return "", err
	}
	st, err := c.stat(real)
	if err != nil {
		return "", err
	}
	if !exportDirMine(st) {
		return "", fmt.Errorf("%s belongs to another account, which can make it writable and rename what is in it, so an export there cannot be kept", given)
	}
	if exportDirWritable(st) && st.Mode()&os.ModeSticky == 0 {
		warnings = append(warnings, fmt.Sprintf("%s is writable by other accounts, so one could rename the staging folder away during an export", real))
	}
	return strings.Join(unique(warnings), "; "), nil
}

// unique keeps each warning once, in order.
func unique(in []string) []string {
	var out []string
	seen := map[string]bool{}
	for _, s := range in {
		if s != "" && !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out
}

// resolve follows dir one component at a time and reports, for every folder or
// link on the way, a folder above it that another account could rename it
// from, and refuses one another account owns. A mount point's own entry is
// skipped, but the walk continues through it: renaming a folder that holds a
// mount point moves the mount path with it. A link met at any depth, including
// one inside another link's target, is checked and its target walked in turn,
// with the components after it carried along so a ".." there applies to the
// resolved path rather than being cleaned away. It returns the path dir
// resolves to, and the warnings met on the way.
func (c pathChecks) resolve(exportDir, dir string, depth int) (string, []string, error) {
	cur := string(filepath.Separator)
	curSt, err := c.stat(cur)
	if err != nil {
		return "", nil, err
	}
	return c.walk(exportDir, cur, curSt, pathComponents(dir), depth)
}

// walk processes rest in order from cur, a folder already resolved. A link's
// target components, then the components after the link, are carried on from
// the link's folder (or the root, for an absolute target), so a ".." there
// applies to the path the operating system would resolve, not a cleaned one.
func (c pathChecks) walk(exportDir, cur string, curSt fs.FileInfo, rest []string, depth int) (string, []string, error) {
	if depth > maxLinkDepth {
		return "", nil, fmt.Errorf("too many levels of symbolic links resolving %s", exportDir)
	}
	var warnings []string
	for i := 0; i < len(rest); i++ {
		name := rest[i]
		switch name {
		case ".":
			continue
		case "..":
			cur = filepath.Dir(cur)
			st, err := c.stat(cur)
			if err != nil {
				return "", nil, err
			}
			curSt = st
			continue
		}
		next := filepath.Join(cur, name)
		li, err := c.lstat(next)
		if err != nil {
			return "", nil, err
		}
		if li.Mode()&os.ModeSymlink != 0 {
			w, err := c.ancestorRenameSafe(exportDir, cur, next, curSt)
			if err != nil {
				return "", nil, err
			}
			warnings = append(warnings, w)
			target, err := c.readlink(next)
			if err != nil {
				return "", nil, err
			}
			// Carry the target and the rest after the link, so each component
			// is resolved in the order the operating system would take them.
			comps := append(pathComponents(target), rest[i+1:]...)
			if filepath.IsAbs(target) {
				cur = string(filepath.Separator)
				st, err := c.stat(cur)
				if err != nil {
					return "", nil, err
				}
				curSt = st
			}
			// A relative target is relative to the link's folder, cur.
			end, more, err := c.walk(exportDir, cur, curSt, comps, depth+1)
			return end, append(warnings, more...), err
		}
		nextSt, err := c.stat(next)
		if err != nil {
			return "", nil, err
		}
		same, err := c.sameFS(nextSt, curSt)
		if err != nil {
			return "", nil, err
		}
		if same {
			// next is not a mount point, so another account with write in cur
			// could rename it.
			w, err := c.ancestorRenameSafe(exportDir, cur, next, curSt)
			if err != nil {
				return "", nil, err
			}
			warnings = append(warnings, w)
		}
		// A mount point cannot be renamed while it is mounted (Linux
		// behaviour; confirm on macOS), so its own entry is skipped. The walk
		// carries on through it: renaming the folder that holds the mount point
		// moves the mount path with it.
		cur, curSt = next, nextSt
	}
	return cur, warnings, nil
}

// pathComponents splits a path into its names, keeping ".." for walk to apply
// to the path it has resolved so far.
func pathComponents(path string) []string {
	var out []string
	for _, name := range strings.Split(path, string(filepath.Separator)) {
		if name != "" {
			out = append(out, name)
		}
	}
	return out
}

// ancestorRenameSafe refuses entry, a child of parent, when parent belongs to
// another account (a folder's owner can always make it writable and rename its
// entries), and warns when parent is writable by group or other, since another
// account there could rename entry. A sticky folder is safe where entry is
// this account's or root's, the entries a sticky folder refuses another account
// to rename; a foreign-owned entry there is refused.
func (c pathChecks) ancestorRenameSafe(exportDir, parent, entry string, parentSt fs.FileInfo) (string, error) {
	sys, ok := parentSt.Sys().(*syscall.Stat_t)
	if !ok {
		return "", fmt.Errorf("the owner of %s cannot be read", parent)
	}
	if uid := uint32(os.Geteuid()); sys.Uid != uid && sys.Uid != 0 {
		return "", fmt.Errorf("%s belongs to another account, which can make it writable and rename %s there, so an export in %s cannot be kept", parent, entry, exportDir)
	}
	if parentSt.Mode().Perm()&0o022 == 0 {
		return "", nil
	}
	if parentSt.Mode()&os.ModeSticky == 0 {
		return fmt.Sprintf("%s is writable by other accounts, so one could rename the export folder %s during an export", parent, exportDir), nil
	}
	li, err := c.lstat(entry)
	if err != nil {
		return "", err
	}
	sys, ok = li.Sys().(*syscall.Stat_t)
	if !ok {
		return "", fmt.Errorf("the owner of %s cannot be read", entry)
	}
	if uid := uint32(os.Geteuid()); sys.Uid != uid && sys.Uid != 0 {
		return "", fmt.Errorf("%s, in %s, belongs to another account, which can rename it there, so an export in %s cannot be kept", entry, parent, exportDir)
	}
	return "", nil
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
