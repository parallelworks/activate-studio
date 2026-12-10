// Package skipfile reads an index's skip files. skip-dirs.txt names the
// folders gufi_dir2index passes over (its --skip-file), one a line. The
// folder scans, the documents pass and the text pass read the same file,
// so the index leaves out what the file lists and nothing else.
// skip-types.txt, beside it, names the file types (".iso") whose files
// keep their names in the index but are not read: gufi_dir2index leaves
// out only whole names, so the passes after it leave these out.
//
// The main folder's files are the lists for all libraries. Each library
// the Studio builds has its own pair, a copy of those that follows them
// until someone changes it (Follow). A person's edits to any of them stay.
package skipfile

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
)

// The files' names, in the index's folder or a library's.
const (
	DirsFile  = "skip-dirs.txt"
	TypesFile = "skip-types.txt"
)

// Default is what a new skip file lists: enrich.py's EXCLUDE_DIRS, then
// .claude and .github, then the folders file servers show their snapshots
// in, each a read only copy of the files around it, so an index that
// entered them would hold every file once for each snapshot: .snapshot
// (NetApp over NFS, and PowerScale), ~snapshot (NetApp over SMB), .zfs
// (ZFS), .snapshots (Btrfs with snapper) and #snapshot (Synology). Then
// the folders a library of a home folder or a whole volume holds that the
// system and tools rewrite all the time, which would have every sync read
// them again: .Trash and .Trashes (the macOS bin, in a home folder and on
// a volume), .Spotlight-V100 and .fseventsd (macOS's own indexes), .npm
// and .cargo (package caches) and .local and .config (Linux and tools'
// data and settings). Then other version control (.svn, .hg); the
// folders that hold keys and tokens, which a home folder's index must
// never hold (.ssh, .gnupg, .aws, .kube, .docker, .azure, .terraform.d);
// toolchains and package caches; and build and tool output, editor
// settings and git worktrees (.worktrees, each a full copy of its repo).
// Only dot names are added: a name matches anywhere in the library, so
// one like tmp, bin, logs or data could be a person's own folder. Names
// match whole, so a Linux volume's .Trash-<uid> cannot be listed for
// every user; a Linux home folder's bin is under .local. Last is the
// Studio's own folder, where an index of a folder around it may be
// (userlibs/indexplace.go).
var Default = []string{".git", "node_modules", ".venv", "venv", "__pycache__", "dist", "build", ".cache", ".pytest_cache", "screenshots", ".ipynb_checkpoints", ".claude", ".github",
	".snapshot", "~snapshot", ".zfs", ".snapshots", "#snapshot",
	".Trash", ".Trashes", ".Spotlight-V100", ".fseventsd", ".npm", ".cargo", ".local", ".config",
	".svn", ".hg",
	".ssh", ".gnupg", ".aws", ".kube", ".docker", ".azure", ".terraform.d",
	".rustup", ".nvm", ".pyenv", ".conda", ".gradle", ".m2", ".gem", ".pnpm-store", ".yarn", ".bun", ".vagrant.d", ".minikube", ".ollama",
	".next", ".nuxt", ".turbo", ".output", ".vercel", ".parcel-cache", ".tox", ".mypy_cache", ".ruff_cache", ".terraform", ".worktrees",
	".idea", ".vscode", ".playwright-mcp", ".devstack", ".tanstack", ".vinxi", ".activate-studio"}

// Earlier are the lists earlier Studios wrote as Default. A skip file that
// lists one of them, in its order, is one no one has changed, and is
// written again with Default.
var Earlier = [][]string{
	{".git", "node_modules", ".venv", "venv", "__pycache__", "dist", "build", ".cache", ".pytest_cache", "screenshots", ".ipynb_checkpoints", ".claude", ".github"},
	{".git", "node_modules", ".venv", "venv", "__pycache__", "dist", "build", ".cache", ".pytest_cache", "screenshots", ".ipynb_checkpoints", ".claude", ".github",
		".snapshot", "~snapshot", ".zfs", ".snapshots", "#snapshot"},
	{".git", "node_modules", ".venv", "venv", "__pycache__", "dist", "build", ".cache", ".pytest_cache", "screenshots", ".ipynb_checkpoints", ".claude", ".github",
		".snapshot", "~snapshot", ".zfs", ".snapshots", "#snapshot", ".activate-studio"},
	{".git", "node_modules", ".venv", "venv", "__pycache__", "dist", "build", ".cache", ".pytest_cache", "screenshots", ".ipynb_checkpoints", ".claude", ".github",
		".snapshot", "~snapshot", ".zfs", ".snapshots", "#snapshot",
		".Trash", ".Trashes", ".Spotlight-V100", ".fseventsd", ".npm", ".cargo", ".local", ".config"},
	Default[: len(Default)-1 : len(Default)-1], // before the Studio's own folder
}

// Parse is the names b lists, read as gufi_dir2index reads its skip file:
// one a line, without the line's trailing CR and LF, empty lines left out.
func Parse(b []byte) []string {
	names := []string{}
	for _, l := range strings.Split(string(b), "\n") {
		if l = strings.TrimRight(l, "\r"); l != "" {
			names = append(names, l)
		}
	}
	return names
}

// Read is the names file lists.
func Read(file string) ([]string, error) {
	b, err := os.ReadFile(file)
	if err != nil {
		return nil, err
	}
	return Parse(b), nil
}

// writing is held while a new file is written, so two callers never both
// write one.
var writing sync.Mutex

// Ensure is the names file lists. Where there is no file yet it is written
// first, listing seed's names; a file that exists is never written. One
// that cannot be read answers seed's names.
func Ensure(file string, seed func() []string) []string {
	names, err := Read(file)
	if err == nil {
		return names
	}
	if !errors.Is(err, fs.ErrNotExist) {
		return seed()
	}
	// Outside the lock: seed may read another skip file through Ensure.
	names = seed()
	writing.Lock()
	defer writing.Unlock()
	if got, err := Read(file); err == nil {
		return got
	}
	write(file, names)
	return names
}

// Write makes file list names, one a line, whole or not at all.
func Write(file string, names []string) error {
	writing.Lock()
	defer writing.Unlock()
	return write(file, names)
}

// write is Write, the lock held.
func write(file string, names []string) error {
	// Whole or not at all, for a reader that does not take the lock.
	dir := filepath.Dir(file)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	// 0644 less the umask, as os.WriteFile made the file before.
	tmp := filepath.Join(dir, fmt.Sprintf(".skip-%d-%d.tmp", os.Getpid(), time.Now().UnixNano()))
	w, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return err
	}
	var werr error
	if len(names) > 0 {
		_, werr = w.WriteString(strings.Join(names, "\n") + "\n")
	}
	cerr := w.Close()
	if werr == nil {
		werr = cerr
	}
	if werr == nil {
		werr = os.Rename(tmp, file)
	}
	if werr != nil {
		os.Remove(tmp)
	}
	return werr
}

// Dirs is the list for all libraries in file (the main folder's
// skip-dirs.txt): Default where there is none, and Default too where it
// lists one of the Earlier defaults, as an earlier Studio wrote it.
func Dirs(file string) []string {
	names := Ensure(file, func() []string { return Default })
	for _, e := range Earlier {
		if slices.Equal(names, e) {
			if Write(file, Default) == nil {
				return slices.Clone(Default)
			}
		}
	}
	return names
}

// Types is the list of file types in file, as Clean makes them; none
// where there is no file, which is written then, empty, for a person to
// find beside skip-dirs.txt.
func Types(file string) []string {
	return CleanTypes(Ensure(file, func() []string { return []string{} }))
}

// seedOf is the file beside a library's list that holds what the Studio
// last wrote in it.
func seedOf(file string) string {
	return filepath.Join(filepath.Dir(file), "."+filepath.Base(file)+".seed")
}

// Follow is the list in file, a library's, which starts as a copy of the
// list for all (all) and follows it while no one has changed it. What the
// Studio writes in the file it also keeps beside it (its seed); while the
// file lists just what the seed does, it is written again with all's
// names when those change. A file someone has changed is theirs and is
// left as it is: own is true. A file written before seeds were kept is
// taken as unchanged where it lists all's names or one of earlier, in
// their order: what an earlier Studio copied into it.
func Follow(file string, all []string, earlier [][]string) (names []string, own bool) {
	names, err := Read(file)
	if errors.Is(err, fs.ErrNotExist) {
		Reset(file, all)
		return slices.Clone(all), false
	}
	if err != nil {
		return all, false
	}
	seed, serr := Read(seedOf(file))
	switch {
	case serr == nil:
		if !slices.Equal(names, seed) {
			return names, true
		}
	case slices.Equal(names, all) || slices.ContainsFunc(earlier, func(e []string) bool { return slices.Equal(names, e) }):
	default:
		return names, true
	}
	if !slices.Equal(names, all) || serr != nil {
		Reset(file, all)
	}
	return slices.Clone(all), false
}

// Reset makes file a copy of all that follows it again (Follow).
func Reset(file string, all []string) error {
	writing.Lock()
	defer writing.Unlock()
	if err := write(seedOf(file), all); err != nil {
		return err
	}
	return write(file, all)
}

// Own makes file list names, a list of its own: it no longer follows the
// list for all, unless names are just what it last followed.
func Own(file string, names []string) error { return Write(file, names) }

// CleanDirs is names as a list of folder names: each trimmed, those that
// cannot be a folder's name ("", ".", "..", any with a slash) left out,
// and each once.
func CleanDirs(names []string) []string {
	out := []string{}
	for _, n := range names {
		n = strings.TrimSpace(n)
		if n == "" || n == "." || n == ".." || strings.ContainsAny(n, "/\\") || slices.Contains(out, n) {
			continue
		}
		out = append(out, n)
	}
	return out
}

// CleanTypes is names as a list of file types: each trimmed and in lower
// case, "*.iso" and "iso" as ".iso", empty ones left out, and each once.
func CleanTypes(names []string) []string {
	out := []string{}
	for _, n := range names {
		n = strings.ToLower(strings.TrimSpace(n))
		n = strings.TrimLeft(n, "*")
		if !strings.HasPrefix(n, ".") {
			n = "." + n
		}
		if n == "." || strings.ContainsAny(n, "/\\") || slices.Contains(out, n) {
			continue
		}
		out = append(out, n)
	}
	return out
}

// TypeOf is whether a file's name ends in one of types (CleanTypes),
// case aside.
func TypeOf(name string, types []string) bool {
	if len(types) == 0 {
		return false
	}
	lower := strings.ToLower(name)
	for _, t := range types {
		if strings.HasSuffix(lower, t) {
			return true
		}
	}
	return false
}

// Set is names as a set.
func Set(names []string) map[string]bool {
	m := make(map[string]bool, len(names))
	for _, n := range names {
		m[n] = true
	}
	return m
}
