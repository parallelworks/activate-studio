// Package skipfile reads an index's skip file: the names of the folders
// gufi_dir2index passes over (its --skip-file), one a line. The folder
// scans, the documents pass and the text pass read the same file, so the
// index leaves out what the file lists and nothing else. The Studio writes
// a skip file only when there is none, so a person's edits to it stay.
package skipfile

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// Default is what a new skip file lists: enrich.py's EXCLUDE_DIRS, then
// .claude and .github.
var Default = []string{".git", "node_modules", ".venv", "venv", "__pycache__", "dist", "build", ".cache", ".pytest_cache", "screenshots", ".ipynb_checkpoints", ".claude", ".github"}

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
	// Whole or not at all, for a reader that does not take the lock.
	dir := filepath.Dir(file)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return names
	}
	// 0644 less the umask, as os.WriteFile made the file before.
	tmp := filepath.Join(dir, fmt.Sprintf(".skip-dirs-%d-%d.tmp", os.Getpid(), time.Now().UnixNano()))
	w, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return names
	}
	var werr error
	if len(names) > 0 {
		_, werr = w.WriteString(strings.Join(names, "\n") + "\n")
	}
	if cerr := w.Close(); werr != nil || cerr != nil || os.Rename(tmp, file) != nil {
		os.Remove(tmp)
	}
	return names
}

// Set is names as a set.
func Set(names []string) map[string]bool {
	m := make(map[string]bool, len(names))
	for _, n := range names {
		m[n] = true
	}
	return m
}
