package config

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// RootMarkName is the file, in INDEX_DIR (and INDEX_BASE before it), that
// names the folder the main index is of; ReconcileFolder writes it.
const RootMarkName = "indexed-root"

// MainIndexedBefore says the main folder kbRoot was indexed before: its
// index tree gufiIndex has its top database, and the mark ReconcileFolder
// keeps (RootMarkName in indexDir, else in indexBase) names this folder.
// The seed at start, the hold on writes (libraries.Registry.HeldWhy), the
// listing's missing and the sync's own hold (index) all ask it, so they cannot
// come to differ. A main folder not there, or empty, that was never
// indexed lost nothing: the first write makes it, as before.
//
// A mark naming another folder does not count: after Change folder, and
// before ReconcileFolder has put the old index aside, gufi/<base name> can
// be the tree of another folder of the same base name. No mark at all is
// an index from before the mark, which ReconcileFolder takes as this
// folder's; a mark that cannot be read counts, so a doubt keeps the index.
func MainIndexedBefore(kbRoot, gufiIndex, indexDir, indexBase string) bool {
	if gufiIndex == "" || !fileThere(filepath.Join(gufiIndex, "db.db")) {
		return false
	}
	if indexDir == "" {
		indexDir = indexBase
	}
	for _, dir := range []string{indexDir, indexBase} {
		if dir == "" {
			continue
		}
		b, err := os.ReadFile(filepath.Join(dir, RootMarkName))
		switch {
		case errors.Is(err, fs.ErrNotExist):
			continue
		case err != nil:
			return true
		}
		return SameFolder(strings.TrimSpace(string(b)), kbRoot)
	}
	return true
}

// SameFolder says a and b name the same folder: the same absolute path, or
// the same folder once links are followed.
func SameFolder(a, b string) bool {
	x, _ := filepath.Abs(a)
	y, _ := filepath.Abs(b)
	if x == y {
		return true
	}
	ra, e1 := filepath.EvalSymlinks(a)
	rb, e2 := filepath.EvalSymlinks(b)
	return e1 == nil && e2 == nil && ra == rb
}

func fileThere(p string) bool { _, err := os.Stat(p); return err == nil }
