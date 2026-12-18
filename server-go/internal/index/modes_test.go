package index

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
)

// makeReadOnly makes every folder under root 0555 and every file 0444, as a
// read-only share or snapshot is, and opens them again when the test ends.
func makeReadOnly(t *testing.T, root string) {
	t.Helper()
	var dirs []string
	filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			dirs = append(dirs, p)
		} else {
			os.Chmod(p, 0o444)
		}
		return nil
	})
	slices.Reverse(dirs)
	for _, d := range dirs {
		os.Chmod(d, 0o555)
	}
	t.Cleanup(func() { openTree(root) })
}

// changeIn opens a read-only folder for fn, then makes it read only again
// with its time moved on, so a sync cannot miss the change.
func changeIn(t *testing.T, dir string, fn func()) {
	t.Helper()
	os.Chmod(dir, 0o755)
	fn()
	later := time.Now().Add(5 * time.Second)
	os.Chtimes(dir, later, later)
	os.Chmod(dir, 0o555)
}

func TestModesOfALockedTree(t *testing.T) {
	if !lockingUser() {
		t.Skip("root writes in any folder")
	}
	if !locks(0o500) || !locks(0o055) || locks(0o700) {
		t.Error("locks: a folder locks unless its owner may read, write and enter it")
	}
	got := LockedUnder([]Locked{{"", []string{"a"}}, {"a", []string{"b"}}, {"a/b", []string{}}, {"ab", []string{}}}, "a")
	if fmt.Sprint(got) != "[{ [b]} {b []}]" {
		t.Errorf("LockedUnder %v", got)
	}

	// A tree an earlier build left with folders of mode 0555 is removed whole.
	tree := filepath.Join(t.TempDir(), "old")
	write(t, filepath.Join(tree, "x", "y", "db.db"), "")
	write(t, filepath.Join(tree, "x", "db.db"), "")
	os.Chmod(filepath.Join(tree, "x", "y"), 0o555)
	os.Chmod(filepath.Join(tree, "x"), 0o555)
	if err := rmTree(tree); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(tree); !os.IsNotExist(err) {
		t.Errorf("the tree is still there: %v", err)
	}
	if err := rmTree(filepath.Join(filepath.Dir(tree), "never-there")); err != nil {
		t.Errorf("a tree that was never there: %v", err)
	}

	// What gufi_dir2index could not make is named by its source folder.
	stderr := "Creating GUFI tree\nmkdir /ix/.build/archive/reports/deep/db.db failure: 13 Permission denied\nmkdir /elsewhere/db.db failure: 13 Permission denied\n"
	if got := unmadeIndexDirs(stderr); !slices.Equal(got, []string{"/ix/.build/archive/reports/deep", "/elsewhere"}) {
		t.Errorf("unmadeIndexDirs %v", got)
	}
	for _, c := range [][2]string{
		{"/ix/.build/archive/reports/deep", "/src/archive/reports/deep"},
		{"/ix/.build/archive", "/src/archive"},
		{"/elsewhere", ""},
	} {
		if got := sourceOf(c[0], "/ix/.build/archive", "/src/archive"); got != c[1] {
			t.Errorf("sourceOf(%s) = %q, want %q", c[0], got, c[1])
		}
	}
	// Not taken for a source folder the build could not read.
	if got := DeniedPaths(stderr); len(got) != 0 {
		t.Errorf("DeniedPaths %v", got)
	}
}

// gufi_dir2index gives each index folder its source folder's mode before
// the folders inside it make theirs, so without help everything inside a
// 0555 folder was left out and the build failed as it moved the tree into
// place.
func TestAReadOnlyMainFolderBuildsWholeAndSyncs(t *testing.T) {
	if runtime.GOOS == "windows" || !lockingUser() {
		t.Skip("needs folder modes that keep their owner out")
	}
	f := newFixture(t)
	write(t, filepath.Join(f.kb, "reports", "q1.md"), "first quarter wombatword\n")
	write(t, filepath.Join(f.kb, "reports", "deep", "inner", "q2.md"), "second quarter numbatword\n")
	write(t, filepath.Join(f.kb, "scans", "page.md"), "a scanned page\n")
	makeReadOnly(t, f.kb)

	_, body, _ := f.do("POST", "/api/index/build", map[string]any{})
	if job := f.finished(int(body["id"].(float64))); job.State != "done" {
		t.Fatalf("build %s: %v", job.State, job.Error)
	}
	root := f.ix.P.GufiIndex
	if w := words(t, filepath.Join(root, "reports", "deep", "inner", "db.db")); len(w) != 1 || w[0][1] != "q2.md" {
		t.Fatalf("a folder three levels inside a 0555 one: %q", w)
	}
	for _, rel := range []string{"", "reports", "reports/deep", "reports/deep/inner", "scans"} {
		st, err := os.Stat(filepath.Join(root, rel))
		if err != nil || st.Mode().Perm() != 0o755 {
			t.Errorf("index folder %q: %v %v", rel, st.Mode(), err)
		}
	}

	changeIn(t, filepath.Join(f.kb, "reports", "deep"), func() {
		write(t, filepath.Join(f.kb, "reports", "deep", "q4.md"), "fourth quarter bilbyword\n")
	})
	_, body, _ = f.do("POST", "/api/index/sweep", nil)
	if changed := fmt.Sprint(body["changed"]); !strings.Contains(changed, "reports") {
		t.Fatalf("sweep %v", body)
	}
	if w := words(t, filepath.Join(root, "reports", "deep", "db.db")); !slices.ContainsFunc(w, func(r [3]string) bool { return r[1] == "q4.md" }) {
		t.Errorf("the new file is not indexed: %q", w)
	}
	if w := words(t, filepath.Join(root, "reports", "deep", "inner", "db.db")); len(w) != 1 {
		t.Errorf("the folder below it is gone: %q", w)
	}
}
