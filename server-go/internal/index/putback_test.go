package index

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// A folder put back from an earlier copy (mv beta beta-bad; mv beta-1101
// beta) is synced with the folders in it, though their times are older
// than those recorded for the folders they replaced.
func TestAFolderPutBackIsSyncedWithTheFoldersInIt(t *testing.T) {
	f := newFixture(t)
	kept := filepath.Join(t.TempDir(), "beta-1101")
	write(t, filepath.Join(kept, "note.md"), "beta as it was\n")
	write(t, filepath.Join(kept, "inner", "note.md"), "the earlier inner names the okapi\n")
	time.Sleep(20 * time.Millisecond)
	write(t, filepath.Join(f.kb, "beta", "inner", "note.md"), "the newer inner names the axolotl\n")
	buildDone(t, f)

	time.Sleep(20 * time.Millisecond)
	if err := os.Rename(filepath.Join(f.kb, "beta"), filepath.Join(t.TempDir(), "beta-bad")); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(kept, filepath.Join(f.kb, "beta")); err != nil {
		t.Fatal(err)
	}
	_, body, _ := f.do("POST", "/api/index/sweep", nil)
	root := f.ix.P.GufiIndex
	if got := textOf(t, filepath.Join(root, "beta", "db.db"), "note.md"); got != "beta as it was\n" {
		t.Fatalf("beta itself was not synced (changed %v): %q", body["changed"], got)
	}
	if got := textOf(t, filepath.Join(root, "beta", "inner", "db.db"), "note.md"); got != "the earlier inner names the okapi\n" {
		t.Errorf("after the sync (changed %v) beta/inner is indexed as %q", body["changed"], got)
	}
}
