package index

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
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

// The main folder found with nothing at all in it and another folder than
// the one indexed, or not there, as a drive not connected leaves it: a sync
// keeps its index as it was, and says so till a sync finds files again,
// with nothing in it indexed again that did not change. Rebuild empties
// it. Emptied by its owner, the same folder, it syncs as before.
func TestTheMainFolderFoundEmptyKeepsItsIndex(t *testing.T) {
	f := newFixture(t)
	said := func() bool { e, _ := f.ix.FolderEmpty(); return e }
	other := func() bool { _, o := f.ix.FolderEmpty(); return o }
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
	if got := dbs(); len(got) != len(before) || !said() || !other() {
		t.Fatalf("a main folder found empty: %v left of %v, said %v, another folder %v", got, before, said(), other())
	}
	sync()
	if !said() {
		t.Fatal("a second sync: not said")
	}

	// Its files back.
	os.RemoveAll(f.kb)
	if err := os.Rename(away, f.kb); err != nil {
		t.Fatal(err)
	}
	time.Sleep(10 * time.Millisecond)
	sync()
	if said() {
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
	if !said() {
		t.Fatal("emptied: not said")
	}
	f.build()
	sync()
	if said() || IndexHolds(f.ix.P.GufiIndex) {
		t.Fatalf("after Rebuild: said %v, holds %v", said(), IndexHolds(f.ix.P.GufiIndex))
	}
	// Empty from the start of this index: a sync says nothing.
	sync()
	if said() {
		t.Fatal("an index of an empty folder: said")
	}

	// Its owner empties the folder itself: the same folder, so the sync
	// goes on as before and the index follows.
	os.RemoveAll(f.kb)
	if err := os.Rename(away, f.kb); err != nil {
		t.Fatal(err)
	}
	f.build()
	sync()
	if len(dbs()) != len(before) || !IndexHolds(f.ix.P.GufiIndex) {
		t.Fatalf("built again: %v", dbs())
	}
	entries, _ := os.ReadDir(f.kb)
	for _, e := range entries {
		os.RemoveAll(filepath.Join(f.kb, e.Name()))
	}
	sync()
	if said() || IndexHolds(f.ix.P.GufiIndex) || len(dbs()) != 1 {
		t.Fatalf("emptied by its owner: said %v, holds %v, %v", said(), IndexHolds(f.ix.P.GufiIndex), dbs())
	}
}

// HoldOf goes by the top folder's inode: the folder indexed last, emptied,
// is synced; another folder is held, and written in by nothing; where
// either inode is not known, held but written in. A device number changed
// by a restart is not looked at.
func TestHoldOf(t *testing.T) {
	f := newFixture(t)
	f.build()
	f.ix.Sweep(context.Background(), func(string) {})
	ct := LoadCtimes(f.ix.P.SweepState)
	if _, ino := ct.Of(""); ino == 0 {
		t.Fatal("the last pass recorded no inode of the top folder")
	}
	entries, _ := os.ReadDir(f.kb)
	for _, e := range entries {
		os.RemoveAll(filepath.Join(f.kb, e.Name()))
	}
	sc := ScanLatest(f.kb, f.ix.SkipDirs())
	if h := HoldOf(sc, ct, f.ix.P.GufiIndex); h != NoHold {
		t.Fatalf("the folder indexed last, emptied: %v", h)
	}
	other := sc
	other.Ino = map[string]uint64{"": sc.Ino[""] + 1}
	if h := HoldOf(other, ct, f.ix.P.GufiIndex); h != HoldOther {
		t.Fatalf("another folder: %v", h)
	}
	unknown := sc
	unknown.Ino = map[string]uint64{"": 0}
	if h := HoldOf(unknown, ct, f.ix.P.GufiIndex); h != HoldUnknown {
		t.Fatalf("a folder with no inode: %v", h)
	}
	if h := HoldOf(sc, Ctimes{}, f.ix.P.GufiIndex); h != HoldUnknown {
		t.Fatalf("an index from before the inodes were recorded: %v", h)
	}
	// The numbers of a network file system changed by a restart: the
	// index's device numbers move, the inode stays.
	if out, err := exec.Command(filepath.Join(gufiBin, "gufi_sqlite3"), filepath.Join(f.ix.P.GufiIndex, "db.db"), "UPDATE summary SET dev = dev + 7;").CombinedOutput(); err != nil || strings.Contains(string(out), "Error") {
		t.Fatalf("%s %v", out, err)
	}
	if h := HoldOf(sc, ct, f.ix.P.GufiIndex); h != NoHold {
		t.Fatalf("another device number, the same inode: %v", h)
	}
	// A whole folder is never held, whatever is recorded.
	write(t, filepath.Join(f.kb, "a.md"), "a")
	if h := HoldOf(ScanLatest(f.kb, f.ix.SkipDirs()), Ctimes{}, f.ix.P.GufiIndex); h != NoHold {
		t.Fatalf("a folder with a file: %v", h)
	}
}
