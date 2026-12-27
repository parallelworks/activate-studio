package index

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/skipfile"
)

// Nothing at all is nothing but what a file manager or a file system leaves
// in a folder: Finder's and Explorer's own files, and an empty lost+found.
func TestEmptyNow(t *testing.T) {
	root := filepath.Join(t.TempDir(), "drive")
	for _, n := range []string{".DS_Store", ".localized", "desktop.ini", "Thumbs.db", "inner/.DS_Store"} {
		write(t, filepath.Join(root, n), "x")
	}
	if err := os.Mkdir(filepath.Join(root, "lost+found"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, ".git", "objects"), 0o755); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(root, ".git", "HEAD"), "passed over, as the index passes it")
	if !EmptyNow(ScanLatest(root, skipfile.Default)) {
		t.Fatal("a folder with nothing at all in it is not empty")
	}
	if EmptyNow(ScanOne(root, skipfile.Default)) {
		t.Fatal("a scan of one folder alone tells of the tree")
	}
	if EmptyNow(ScanLatest(filepath.Join(root, "not-there"), skipfile.Default)) {
		t.Fatal("a folder not there is empty")
	}
	write(t, filepath.Join(root, "inner", "deep", "a.md"), "a file")
	if EmptyNow(ScanLatest(root, skipfile.Default)) {
		t.Fatal("a folder with a file in it is empty")
	}
	if IndexHolds(filepath.Join(root, "no-index")) {
		t.Fatal("no index holds files")
	}
}

// The main folder found with nothing at all in it, or not there, as a
// drive not connected leaves it: a sync keeps its index as it was, and
// says so till a sync finds files again, with nothing in it indexed again
// that did not change. Rebuild empties it.
func TestTheMainFolderFoundEmptyKeepsItsIndex(t *testing.T) {
	f := newFixture(t)
	f.build()
	sync := func() []string { return f.ix.Sweep(context.Background(), func(string) {}) }
	sync()
	dbs := func() []string {
		var out []string
		filepath.WalkDir(f.ix.P.GufiIndex, func(p string, d os.DirEntry, err error) error {
			if err == nil && d.Name() == "db.db" {
				rel, _ := filepath.Rel(f.ix.P.GufiIndex, p)
				out = append(out, rel)
			}
			return nil
		})
		return out
	}
	before := dbs()
	if len(before) != 4 || !IndexHolds(f.ix.P.GufiIndex) {
		t.Fatalf("the index built: %v", before)
	}
	inner := filepath.Join(f.ix.P.GufiIndex, "beta", "inner", "db.db")
	st, _ := os.Stat(inner)
	innerAt := st.ModTime()

	away := f.kb + "-away"
	if err := os.Rename(f.kb, away); err != nil {
		t.Fatal(err)
	}
	// Not there: kept.
	if got := sync(); len(got) != 0 {
		t.Fatalf("a sync of a main folder not there: %v", got)
	}
	if got := dbs(); len(got) != len(before) {
		t.Fatalf("a main folder not there: %v left of %v", got, before)
	}
	// Empty: kept, and said.
	write(t, filepath.Join(f.kb, ".DS_Store"), "finder")
	if got := sync(); len(got) != 0 {
		t.Fatalf("a sync of a main folder found empty: %v", got)
	}
	if got := dbs(); len(got) != len(before) || !f.ix.FolderEmpty() {
		t.Fatalf("a main folder found empty: %v left of %v, said %v", got, before, f.ix.FolderEmpty())
	}
	sync()
	if !f.ix.FolderEmpty() {
		t.Fatal("a second sync: not said")
	}

	// Its files back.
	os.RemoveAll(f.kb)
	if err := os.Rename(away, f.kb); err != nil {
		t.Fatal(err)
	}
	time.Sleep(10 * time.Millisecond)
	sync()
	if f.ix.FolderEmpty() {
		t.Fatal("its files back: still said")
	}
	if got := dbs(); len(got) != len(before) {
		t.Fatalf("its files back: %v of %v", got, before)
	}
	if st, _ := os.Stat(inner); !st.ModTime().Equal(innerAt) {
		t.Fatal("its files back: a folder that did not change was indexed again")
	}

	// Emptied by its owner, then Rebuild: an empty index, and nothing said.
	if err := os.Rename(f.kb, away); err != nil {
		t.Fatal(err)
	}
	os.Mkdir(f.kb, 0o755)
	sync()
	if !f.ix.FolderEmpty() {
		t.Fatal("emptied: not said")
	}
	f.build()
	sync()
	if f.ix.FolderEmpty() || IndexHolds(f.ix.P.GufiIndex) {
		t.Fatalf("after Rebuild: said %v, holds %v", f.ix.FolderEmpty(), IndexHolds(f.ix.P.GufiIndex))
	}
	// Empty from the start of this index: a sync says nothing.
	sync()
	if f.ix.FolderEmpty() {
		t.Fatal("an index of an empty folder: said")
	}
}
