package index

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// The build indexes dot folders and dot files other than those the skip
// file names, and a sync follows them: a hidden folder deleted leaves the
// index, and a hidden file edited is indexed with its new text.
func TestHiddenFoldersAndFilesAreSyncedAsTheyAreBuilt(t *testing.T) {
	f := newFixture(t)
	write(t, filepath.Join(f.kb, "alpha", ".drafts", "plan.md"), "the plan for the wombat heist\n")
	write(t, filepath.Join(f.kb, "beta", ".notes.md"), "the first notes name the dingo\n")
	buildDone(t, f)
	hidden := filepath.Join(f.ix.P.GufiIndex, "alpha", ".drafts", "db.db")
	if got := textOf(t, hidden, "plan.md"); !strings.Contains(got, "wombat heist") {
		t.Fatalf("the build did not index the hidden folder: %q", got)
	}
	beta := filepath.Join(f.ix.P.GufiIndex, "beta", "db.db")
	if got := textOf(t, beta, ".notes.md"); !strings.Contains(got, "dingo") {
		t.Fatalf("the build did not index the hidden file: %q", got)
	}

	time.Sleep(20 * time.Millisecond)
	os.RemoveAll(filepath.Join(f.kb, "alpha", ".drafts"))
	write(t, filepath.Join(f.kb, "beta", ".notes.md"), "the newer notes name the quoll\n")
	_, body, _ := f.do("POST", "/api/index/sweep", nil)
	if exists(hidden) {
		t.Errorf("after the sync (changed %v) the deleted alpha/.drafts is still indexed", body["changed"])
	}
	if got := textOf(t, beta, ".notes.md"); !strings.Contains(got, "quoll") {
		t.Errorf("after the sync (changed %v) beta/.notes.md is indexed as %q", body["changed"], got)
	}
}
