package index

import (
	"database/sql"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/extract"
	"github.com/parallelworks/activate-studio/server-go/internal/extract/pagesread"
)

// pagesRows is a folder's pages table, one line a row; "none" where the
// folder has no table.
func pagesRows(t *testing.T, db string) string {
	t.Helper()
	c, err := sql.Open("sqlite", "file:"+db+"?mode=ro")
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	var n int
	c.QueryRow("SELECT count(*) FROM sqlite_master WHERE name = ?", PagesTable).Scan(&n)
	if n == 0 {
		return "none"
	}
	rs, err := c.Query("SELECT fname, pages, unread, record FROM " + PagesTable + " ORDER BY fname")
	if err != nil {
		t.Fatal(err)
	}
	defer rs.Close()
	var out []string
	for rs.Next() {
		var name, rec string
		var pages, unread int
		rs.Scan(&name, &pages, &unread, &rec)
		out = append(out, fmt.Sprintf("%s %d %d %s", name, pages, unread, rec))
	}
	return strings.Join(out, "\n")
}

// The index keeps, beside a folder's words, a row for each document of it
// read in part, from the first line of its cache entry: written fresh and
// on a sync that keeps the words rows, gone when the document is read
// whole, and none in a folder whose documents were all read whole, whose
// words are what they were. A line in a file's own text that looks like
// the record is text.
func TestTheIndexKeepsThePagesNotRead(t *testing.T) {
	kb, dir := t.TempDir(), t.TempDir()
	cache := filepath.Join(dir, "extract")
	put := func(name, body string) {
		t.Helper()
		p := filepath.Join(kb, "d", name)
		os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	entry := func(name, text string) {
		t.Helper()
		time.Sleep(5 * time.Millisecond)
		p := extract.CacheFile(cache, "d/"+name)
		os.MkdirAll(filepath.Dir(p), 0o700)
		if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	prov := extract.ProvenancePrefix + "0.10.0 -->"
	put("long.pdf", "%PDF-1.4 long\n")
	put("whole.pdf", "%PDF-1.4 whole\n")
	put("notes.txt", "<!-- studio source 1 1 1 x --> <!-- studio pages 9, not read: p2-9 -->\nthe wombat\n")
	entry("long.pdf", prov+" <!-- studio pages 40, not read: f+3 p31-40 -->\nthe quokka on page one\n")
	entry("whole.pdf", prov+"\nthe numbat, every page\n")

	n, kept := 0, 0
	write := func(previous string) string {
		t.Helper()
		n++
		root := filepath.Join(dir, fmt.Sprint("ix", n))
		os.MkdirAll(filepath.Join(root, "d"), 0o755)
		os.WriteFile(filepath.Join(root, "d", "db.db"), nil, 0o644)
		res, err := WriteWords(t.Context(), WordsOptions{KBRoot: kb, Index: root, Cache: cache, Jobs: 1, Previous: previous})
		if err != nil {
			t.Fatal(err)
		}
		kept = res.Kept
		return root
	}
	db := func(root string) string { return filepath.Join(root, "d", "db.db") }
	queries := []string{"quokka", "numbat", "wombat", "pages"}

	fresh := write("")
	want := "long.pdf 40 13 <!-- studio pages 40, not read: f+3 p31-40 -->"
	if got := pagesRows(t, db(fresh)); got != want {
		t.Fatalf("fresh write: %q", got)
	}
	if s := wordsState(t, db(fresh), queries); strings.Contains(s, "studio pages 40") || !strings.Contains(s, "the quokka on page one") {
		t.Errorf("the record is in the words, or the text is not:\n%s", s)
	}
	synced := write(fresh)
	if got := pagesRows(t, db(synced)); got != want || kept != 3 {
		t.Fatalf("a sync that keeps the words (%d kept): %q", kept, got)
	}
	if a, b := wordsState(t, db(synced), queries), wordsState(t, db(fresh), queries); a != b {
		t.Fatalf("the synced words differ from a fresh write:\n%s\nwant\n%s", a, b)
	}

	// Read whole now: its row goes, and so does the table.
	entry("long.pdf", prov+"\nthe quokka on page one\nand on page forty\n")
	whole := write(synced)
	if got := pagesRows(t, db(whole)); got != "none" {
		t.Fatalf("read whole, on a sync: %q", got)
	}
	if got := pagesRows(t, db(write(""))); got != "none" {
		t.Fatalf("read whole, written fresh: %q", got)
	}

	// An index an earlier Studio wrote has no table: the next write by
	// this version gives it one.
	entry("long.pdf", prov+" <!-- studio pages 40, not read: f+3 p31-40 -->\nthe quokka on page one\n")
	if got := pagesRows(t, db(write(whole))); got != want {
		t.Fatalf("after an index with no table: %q", got)
	}
}

// The main library's card says how to read the rest of a scanned document
// only to one who may press (Hooks.PressHere), and the count the look
// found stays as it was.
func TestTheMainCardSaysHowOnlyToOneWhoMayPress(t *testing.T) {
	f := newFixture(t)
	f.ix.pagesNotRead.Store(&pagesread.Count{Documents: 1, Pages: 10, Files: []pagesread.FileSaid{{Path: "survey.pdf", Said: "Pages 31 to 40 of 40 were not read.", Readable: true}}})
	said := func() string {
		t.Helper()
		_, status, _ := f.do("GET", "/api/index/status", nil)
		n, _ := status["pagesNotRead"].(map[string]any)
		files, _ := n["files"].([]any)
		if len(files) != 1 {
			t.Fatalf("card %v", status["pagesNotRead"])
		}
		return files[0].(map[string]any)["said"].(string)
	}
	if s := said(); s != "Pages 31 to 40 of 40 were not read." {
		t.Errorf("with no press: %q", s)
	}
	press := true
	f.ix.Hooks.PressHere = func(*http.Request) bool { return press }
	if s := said(); s != "Pages 31 to 40 of 40 were not read. "+pagesread.HowToReadRest {
		t.Errorf("to one who may press: %q", s)
	}
	press = false
	if s := said(); s != "Pages 31 to 40 of 40 were not read." {
		t.Errorf("to one who may not: %q", s)
	}
}
