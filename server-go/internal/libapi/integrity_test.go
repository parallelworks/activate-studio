package libapi

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/dbstamp"
	"github.com/parallelworks/activate-studio/server-go/internal/index"
)

// An added library's sync keeps its index whole as the main library's
// does: every database is stamped; one deleted or replaced by another tool
// is indexed again, a damaged one a search notes too; a lost index is
// built again; a renamed folder keeps its index and is not read again.
func TestAnAddedLibrarySyncKeepsItsIndexWhole(t *testing.T) {
	f := newBuildFixture(t)
	papers := filepath.Join(f.dir, "papers")
	put(t, filepath.Join(papers, "intro.md"), "# Introduction\nThe turbine blade study.\n")
	put(t, filepath.Join(papers, "data", "runs.md"), "the okapi runs\n")
	put(t, filepath.Join(papers, "data", "deep", "notes.md"), "the quokka notes\n")
	pidx := filepath.Join(f.dir, "indexes", "papers")
	if code, r := f.call("POST", "/api/libraries/build", map[string]any{"sourceRoot": papers, "indexRoot": pidx, "label": "Papers", "create": true}); code != 200 {
		t.Fatalf("build: %d %v", code, r)
	}
	f.waitReady("papers")
	tree := filepath.Join(pidx, "papers")
	quiet := func(when string) {
		t.Helper()
		if changed, err := f.s.builds.sync("papers"); err != nil || len(changed) != 0 {
			t.Fatalf("%s: indexed %v (%v)", when, changed, err)
		}
	}
	quiet("after the build")
	for _, rel := range []string{"", "data", "data/deep"} {
		if _, ok, _ := dbstamp.Read(filepath.Join(tree, rel, "db.db")); !ok {
			t.Fatalf("%q has no stamp", rel)
		}
	}

	// Replaced by GUFI's own database of the folder: indexed again.
	other := filepath.Join(f.dir, "other")
	if out, err := exec.Command(filepath.Join(testGufi, "gufi_dir2index"), "-n", "1", filepath.Join(papers, "data"), other).CombinedOutput(); err != nil {
		t.Fatalf("gufi: %v %s", err, out)
	}
	raw, _ := os.ReadFile(filepath.Join(other, "data", "db.db"))
	ddb := filepath.Join(tree, "data", "db.db")
	os.WriteFile(ddb+".new", raw, 0o644)
	os.Rename(ddb+".new", ddb)
	if changed, _ := f.s.builds.sync("papers"); !slices.Contains(changed, "data") {
		t.Fatalf("a replaced database: %v", changed)
	}
	if hits := f.hits("okapi", "papers"); len(hits) != 1 {
		t.Fatalf("its text is not back: %v", hits)
	}
	quiet("once replaced and indexed again")

	// Deleted: indexed again.
	os.Remove(filepath.Join(tree, "data", "deep", "db.db"))
	if changed, _ := f.s.builds.sync("papers"); !slices.Contains(changed, "data/deep") {
		t.Fatalf("a deleted database: %v", changed)
	}
	quiet("once deleted and indexed again")

	// Damaged where a search noted it: indexed again.
	os.WriteFile(ddb, []byte(strings.Repeat("not a database ", 400)), 0o644)
	index.NoteDamaged("Error: file is not a database: " + ddb + "\n")
	if changed, _ := f.s.builds.sync("papers"); !slices.Contains(changed, "data") {
		t.Fatalf("a damaged database: %v", changed)
	}
	quiet("once damaged and indexed again")

	// Damaged where nothing noticed: Check index finds it.
	deep := filepath.Join(tree, "data", "deep", "db.db")
	st, _ := os.Stat(deep)
	bad := make([]byte, st.Size())
	copy(bad, "SQLite format 3\x00")
	os.WriteFile(deep, bad, 0o644)
	os.Chtimes(deep, st.ModTime(), st.ModTime())
	if code, r := f.call("POST", "/api/libraries/papers/check-index", nil); code != 200 {
		t.Fatalf("check-index: %d %v", code, r)
	}
	if changed, _ := f.s.builds.sync("papers"); !slices.Contains(changed, "data/deep") {
		t.Fatalf("Check index: %v", changed)
	}
	quiet("once checked and indexed again")

	// Renamed: the index and cache move; nothing below is read again.
	if err := os.Rename(filepath.Join(papers, "data"), filepath.Join(papers, "results")); err != nil {
		t.Fatal(err)
	}
	changed, err := f.s.builds.sync("papers")
	if err != nil || !slices.Contains(changed, "results (moved from data)") || slices.Contains(changed, "results/deep") {
		t.Fatalf("a rename: %v (%v)", changed, err)
	}
	if exists(filepath.Join(tree, "data")) {
		t.Fatal("the old path's index is left")
	}
	if hits := f.hits("quokka", "papers"); len(hits) != 1 || !strings.Contains(hits[0], "results/deep") {
		t.Fatalf("the moved folder's text: %v", hits)
	}
	quiet("after the rename")

	// The whole index lost: built again.
	index.RmTree(tree)
	if changed, _ := f.s.builds.sync("papers"); !slices.Contains(changed, "(index missing)") {
		t.Fatalf("a lost index: %v", changed)
	}
	f.waitReady("papers")
	if !exists(filepath.Join(tree, "db.db")) {
		t.Fatal("not built again")
	}
	quiet("once built again")
}
