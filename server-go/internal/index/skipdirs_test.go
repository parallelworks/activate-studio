package index

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// The sync's folder scan and the build's count of folders read the skip
// file, which is written with the defaults only when missing.
func TestScansReadTheSkipFile(t *testing.T) {
	kb, base := t.TempDir(), t.TempDir()
	for _, d := range []string{"notes", "build/out", "data", "node_modules/pkg", ".hidden"} {
		if err := os.MkdirAll(filepath.Join(kb, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	ix := &Indexer{P: Paths{KBRoot: kb, IndexBase: base, SkipFile: filepath.Join(base, "skip-dirs.txt")}}

	// The scan takes dot names it is not told to skip, so it sees a change
	// in .hidden/ as the build does.
	if got := ix.scanKbDirs().Order; !slices.Equal(got, []string{"", ".hidden", "data", "notes"}) {
		t.Errorf("scan with the defaults: %v", got)
	}
	if b, _ := os.ReadFile(ix.P.SkipFile); !strings.HasPrefix(string(b), ".git\nnode_modules\n") || !strings.Contains(string(b), "\nbuild\n") {
		t.Errorf("new skip file %q", b)
	}

	// Edited: build/ and node_modules/ are indexed, data/ is not.
	write(t, ix.P.SkipFile, "data\n")
	if got := ix.scanKbDirs().Order; !slices.Equal(got, []string{"", ".hidden", "build", "build/out", "node_modules", "node_modules/pkg", "notes"}) {
		t.Errorf("scan with data listed: %v", got)
	}
	// gufi_dir2index enters a folder starting with a dot that is not
	// listed, so the count does too.
	if n, _ := surveyDirs(kb, false, ix.SkipDirs()); n != 7 {
		t.Errorf("surveyDirs counted %d folders, want 7", n)
	}
	if b, _ := os.ReadFile(ix.P.SkipFile); string(b) != "data\n" {
		t.Errorf("the edited file was written: %q", b)
	}
}

// The text pass reads no words under a folder the skip file lists, and
// reads them under one it does not.
func TestWordsFollowTheSkipList(t *testing.T) {
	kb, index := t.TempDir(), t.TempDir()
	cache := filepath.Join(t.TempDir(), "extract")
	for rel, text := range map[string]string{"build/report.md": "the flywheel bench\n", "data/raw.md": "the sprocket readings\n"} {
		write(t, filepath.Join(kb, rel), text)
	}
	for _, d := range []string{"build", "data"} {
		write(t, filepath.Join(index, d, "db.db"), "")
	}
	if _, err := WriteWords(t.Context(), WordsOptions{KBRoot: kb, Index: index, Cache: cache, Jobs: 1, Skip: map[string]bool{"data": true}}); err != nil {
		t.Fatal(err)
	}
	if w := words(t, filepath.Join(index, "build", "db.db")); len(w) != 1 || w[0][1] != "report.md" {
		t.Errorf("build/ words %q", w)
	}
	if w := words(t, filepath.Join(index, "data", "db.db")); len(w) != 0 {
		t.Errorf("data/ words %q", w)
	}
	// With no list, enrich.py's: build/ has no words.
	if _, err := WriteWords(t.Context(), WordsOptions{KBRoot: kb, Index: index, Cache: cache, Jobs: 1}); err != nil {
		t.Fatal(err)
	}
	if w := words(t, filepath.Join(index, "build", "db.db")); len(w) != 0 {
		t.Errorf("build/ words with no list %q", w)
	}
}

// The main folder's skip file is the one list its build, the build's count
// of folders, its text and its sync pass over, and a build leaves the file
// as the person wrote it.
func TestMainSkipFileIsFollowed(t *testing.T) {
	f := newFixture(t)
	// node_modules/ is indexed, alpha/ is not.
	write(t, f.ix.P.SkipFile, "alpha\n")
	code, body, _ := f.do("POST", "/api/index/build", map[string]any{})
	if code != 200 {
		t.Fatalf("%d %v", code, body)
	}
	job := f.finished(int(body["id"].(float64)))
	if job.State != "done" {
		t.Fatalf("%s: %v", job.State, job.Error)
	}
	// The top, beta, beta/inner, node_modules and node_modules/x.
	if p := job.Phases[0]; p.Total != 5 || p.Done != 5 {
		t.Errorf("names counted %d of %d folders, want 5 of 5", p.Done, p.Total)
	}
	root := f.ix.P.GufiIndex
	if _, err := os.Stat(filepath.Join(root, "alpha")); err == nil {
		t.Error("alpha/ is in the index")
	}
	if w := words(t, filepath.Join(root, "node_modules", "x", "db.db")); len(w) != 1 || w[0][1] != "skip.md" {
		t.Errorf("node_modules/x words %q", w)
	}
	if b, _ := os.ReadFile(f.ix.P.SkipFile); string(b) != "alpha\n" {
		t.Errorf("the build wrote over the list: %q", b)
	}

	// A sync passes over the same folders: a change in alpha/ is not
	// indexed, one in node_modules/x is.
	later := time.Now().Add(5 * time.Second)
	write(t, filepath.Join(f.kb, "alpha", "more.md"), "the numbat\n")
	os.Chtimes(filepath.Join(f.kb, "alpha"), later, later)
	write(t, filepath.Join(f.kb, "node_modules", "x", "more.md"), "the bilby\n")
	os.Chtimes(filepath.Join(f.kb, "node_modules", "x"), later, later)
	_, body, _ = f.do("POST", "/api/index/sweep", nil)
	var changed []string
	for _, c := range body["changed"].([]any) {
		changed = append(changed, c.(string))
	}
	if !slices.Contains(changed, "node_modules/x") || slices.ContainsFunc(changed, func(c string) bool { return strings.HasPrefix(c, "alpha") }) {
		t.Errorf("sweep changed %v", changed)
	}
	if _, err := os.Stat(filepath.Join(root, "alpha")); err == nil {
		t.Error("the sync indexed alpha/")
	}
	if w := words(t, filepath.Join(root, "node_modules", "x", "db.db")); len(w) != 2 {
		t.Errorf("node_modules/x words after the sync %q", w)
	}

	// The next sync follows an edit: a folder no longer listed is indexed,
	// and one newly listed leaves the index.
	write(t, f.ix.P.SkipFile, "node_modules\n")
	f.do("POST", "/api/index/sweep", nil)
	_, status, _ := f.do("GET", "/api/index/status", nil)
	changed = changed[:0]
	for _, c := range status["lastChanges"].([]any) {
		changed = append(changed, c.(string))
	}
	if !slices.Contains(changed, "alpha") || !slices.Contains(changed, "node_modules (removed)") {
		t.Errorf("sweep after the edit: last changes %v", changed)
	}
	if w := words(t, filepath.Join(root, "alpha", "db.db")); len(w) != 2 {
		t.Errorf("alpha words once it is not listed %q", w)
	}
	if _, err := os.Stat(filepath.Join(root, "node_modules")); err == nil {
		t.Error("node_modules/ stays in the index once listed")
	}
}
