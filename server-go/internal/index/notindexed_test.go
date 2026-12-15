package index

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/extract"
)

// A document the documents pass read (its text is in the extract cache)
// whose text the words step did not put in the index is counted and named
// with why: a folder the index left out, as a names pass that met only the
// top of a share would. What is left out on purpose is not counted.
func TestDocumentsReadButNotIndexedAreNamed(t *testing.T) {
	kb, index := t.TempDir(), t.TempDir()
	cache := filepath.Join(t.TempDir(), "extract")
	// 254 bytes: it fits a directory entry, and with ".txt" it would not.
	long := "Training/" + strings.Repeat("minutes ", 30) + "minutes-1.docx"
	for _, rel := range []string{"overview.pptx", "Briefings/2025/review.pptx", "Budgets/q1.xlsx", "Training/onboarding.pptx", "Training/scan.png", "build/out.docx", long} {
		write(t, filepath.Join(kb, rel), "a document")
		write(t, extract.CacheFile(cache, rel), "the "+rel+" text\n")
	}
	// Read before, gone since: its entry is no one's.
	write(t, extract.CacheFile(cache, "Archive/gone.docx"), "old text\n")
	// The index has the top folder and Budgets/ only.
	for _, d := range []string{"", "Budgets"} {
		write(t, filepath.Join(index, d, "db.db"), "")
	}
	res, err := WriteWords(t.Context(), WordsOptions{KBRoot: kb, Index: index, Cache: cache, Jobs: 2})
	if err != nil {
		t.Fatal(err)
	}
	if res.Missing != 3 {
		t.Errorf("Missing = %d, want 3: %v", res.Missing, res.Absent)
	}
	// A name too long for its entry, whose entry is cut short, is named too.
	want := map[string]string{
		"Briefings/2025/review.pptx": "its folder is not in the index",
		"Training/onboarding.pptx":   "its folder is not in the index",
		long:                         "its folder is not in the index",
	}
	for _, u := range res.Absent {
		if want[u.Path] != u.Reason {
			t.Errorf("%s: %q, want %q", u.Path, u.Reason, want[u.Path])
		}
		delete(want, u.Path)
	}
	if len(want) > 0 {
		t.Errorf("not named: %v", want)
	}
	// Those in the index are not counted.
	if w := words(t, filepath.Join(index, "db.db")); len(w) != 1 || w[0][1] != "overview.pptx" {
		t.Errorf("top words %q", w)
	}

	// Within a folder's own scope, only its documents are looked at.
	res, err = WriteWords(t.Context(), WordsOptions{KBRoot: kb, Index: index, Cache: cache, Jobs: 1, Subdir: "Budgets"})
	if err != nil || res.Missing != 0 {
		t.Errorf("Budgets/ alone: Missing %d (%v), err %v", res.Missing, res.Absent, err)
	}
	// With every folder in the index, nothing is missing.
	for _, d := range []string{"Briefings", "Briefings/2025", "Training"} {
		write(t, filepath.Join(index, d, "db.db"), "")
	}
	res, err = WriteWords(t.Context(), WordsOptions{KBRoot: kb, Index: index, Cache: cache, Jobs: 2})
	if err != nil || res.Missing != 0 {
		t.Errorf("whole index: Missing %d (%v), err %v", res.Missing, res.Absent, err)
	}
}

// A folder in the index whose source cannot be listed names the documents
// read in it, and says so in the log's warnings.
func TestUnlistedFolderIsNamed(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("a folder's mode keeps it from being listed on Unix, by anyone but root")
	}
	kb, index := t.TempDir(), t.TempDir()
	cache := filepath.Join(t.TempDir(), "extract")
	write(t, filepath.Join(kb, "Plans", "site.docx"), "a document")
	write(t, extract.CacheFile(cache, "Plans/site.docx"), "the site plan\n")
	for _, d := range []string{"", "Plans"} {
		write(t, filepath.Join(index, d, "db.db"), "")
	}
	// Entered, not listed.
	if err := os.Chmod(filepath.Join(kb, "Plans"), 0o311); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(filepath.Join(kb, "Plans"), 0o755) })
	var warned []string
	res, err := WriteWords(t.Context(), WordsOptions{KBRoot: kb, Index: index, Cache: cache, Jobs: 1, Warn: func(s string) { warned = append(warned, s) }})
	if err != nil {
		t.Fatal(err)
	}
	if res.Missing != 1 || len(res.Absent) != 1 || res.Absent[0] != (extract.Unread{Path: "Plans/site.docx", Reason: "its folder could not be listed"}) {
		t.Errorf("Missing %d: %v", res.Missing, res.Absent)
	}
	if len(warned) != 1 {
		t.Errorf("warnings %q", warned)
	}
}

// A file of a type left out keeps its name and gets no words, and is not
// taken for a document read but missing from the index: its extract entry
// from before is no one's.
func TestFileTypesLeftOutGetNoWords(t *testing.T) {
	kb, index := t.TempDir(), t.TempDir()
	cache := filepath.Join(t.TempDir(), "extract")
	write(t, filepath.Join(kb, "notes.md"), "the koala notes")
	write(t, filepath.Join(kb, "run.log"), "the numbat log")
	write(t, filepath.Join(kb, "deck.pptx"), "a document")
	write(t, extract.CacheFile(cache, "deck.pptx"), "the deck text\n")
	write(t, filepath.Join(index, "db.db"), "")
	res, err := WriteWords(t.Context(), WordsOptions{KBRoot: kb, Index: index, Cache: cache, Jobs: 1, SkipTypes: []string{".log", ".pptx"}})
	if err != nil {
		t.Fatal(err)
	}
	if res.Missing != 0 {
		t.Errorf("Missing = %d: %v", res.Missing, res.Absent)
	}
	w := words(t, filepath.Join(index, "db.db"))
	if len(w) != 1 || w[0][1] != "notes.md" {
		t.Errorf("words %q", w)
	}
}
