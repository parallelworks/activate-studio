package kb

import (
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func (b *partsBed) pick(person, query string, paths ...string) (int, map[string]any) {
	b.t.Helper()
	q := `{"paths":["` + strings.Join(paths, `","`) + `"]}`
	return b.do(person, "POST", "/api/kb/download-items?"+query, strings.NewReader(q))
}

func (b *partsBed) fetch(person, url string) *httptest.ResponseRecorder {
	req := httptest.NewRequest("GET", url, nil)
	req.Header.Set("X-Test-Person", person)
	rec := httptest.NewRecorder()
	b.mux.ServeHTTP(rec, req)
	return rec
}

// Several files and folders picked in the Library download as one zip,
// listed first and named for the folder they are in; one file alone is
// answered as a file. What the folder zip leaves out (hidden names, links,
// what is still arriving) is left out here too, two picks with one name
// both go in, and only the person who listed it downloads it.
func TestASelectionDownloadsAsOneZip(t *testing.T) {
	b := newPartsBed(t)
	outside := t.TempDir()
	os.WriteFile(filepath.Join(outside, "secret.txt"), []byte("outside"), 0o644)
	write := func(rel, s string) {
		os.MkdirAll(filepath.Dir(filepath.Join(b.root, rel)), 0o755)
		os.WriteFile(filepath.Join(b.root, rel), []byte(s), 0o644)
	}
	write("reports/plan.md", "# Plan")
	write("reports/q1/notes.txt", "notes")
	write("reports/q1/.secret", "hidden")
	write("reports/q2/notes.txt", "q2 notes")
	write("reports/sub/plan.md", "other plan")
	os.Symlink(outside, filepath.Join(b.root, "reports", "q1", "door"))
	os.Symlink(outside, filepath.Join(b.root, "reports", "door"))

	c, o := b.pick("ada", "", "reports/plan.md", "reports/q1", "reports/sub/plan.md")
	if c != 200 || o["name"] != "reports.zip" && o["name"] != "Selected items.zip" || o["files"] != float64(3) {
		t.Fatalf("list: %d %v", c, o)
	}
	if o["name"] != "Selected items.zip" {
		t.Errorf("items from two folders: %v", o["name"])
	}
	rec := b.fetch("ada", "/api/kb/download-items/"+o["id"].(string))
	if rec.Code != 200 || rec.Header().Get("Content-Type") != "application/zip" {
		t.Fatalf("download: %d %s", rec.Code, rec.Body.String())
	}
	got := zipEntries(t, rec.Body.Bytes())
	if names(got) != "plan (2).md plan.md q1/notes.txt" || got["plan.md"] != "# Plan" || got["plan (2).md"] != "other plan" {
		t.Errorf("zip holds %q", names(got))
	}

	// Items in one folder are named for it.
	c, o = b.pick("ada", "", "reports/q1", "reports/q2")
	if c != 200 || o["name"] != "reports.zip" {
		t.Fatalf("one folder: %d %v", c, o)
	}
	if rec := b.fetch("bob", "/api/kb/download-items/"+o["id"].(string)); rec.Code != 404 {
		t.Errorf("another person's download: %d", rec.Code)
	}
	if got := zipEntries(t, b.fetch("ada", "/api/kb/download-items/"+o["id"].(string)).Body.Bytes()); names(got) != "q1/notes.txt q2/notes.txt" {
		t.Errorf("one folder holds %q", names(got))
	}

	// One file alone is a file, downloaded as itself.
	if c, o := b.pick("ada", "", "reports/plan.md"); c != 200 || o["file"] != true || o["id"] != nil || o["name"] != "plan.md" {
		t.Errorf("one file: %d %v", c, o)
	}
	// One folder alone is its zip.
	if c, o := b.pick("ada", "", "reports/q1"); c != 200 || o["name"] != "q1.zip" || o["file"] != nil {
		t.Errorf("one folder: %d %v", c, o)
	}

	// Nothing outside the library, by a link or by a path.
	for _, p := range [][]string{{"reports/door"}, {"reports/q1/door/secret.txt", "reports/plan.md"}, {"../", "reports/plan.md"}, {"reports/../../x"}} {
		if c, o := b.pick("ada", "", p...); c == 200 {
			t.Errorf("%v: %d %v", p, c, o)
		}
	}
	if c, o := b.pick("ada", "", "reports/gone.txt", "reports/plan.md"); c != 404 {
		t.Errorf("a missing item: %d %v", c, o)
	}
	if c, _ := b.do("ada", "POST", "/api/kb/download-items", strings.NewReader(`{"paths":[]}`)); c != 400 {
		t.Errorf("nothing picked: %d", c)
	}

	// Over the limits, refused before anything is sent, with Transfers
	// named. Sparse files: their size is counted, never read.
	os.MkdirAll(filepath.Join(b.root, "big"), 0o755)
	for _, n := range []string{"parta.bin", "partb.bin"} {
		if err := os.Truncate(filepath.Join(b.root, "big", n), 0); err != nil {
			os.WriteFile(filepath.Join(b.root, "big", n), nil, 0o644)
		}
		os.Truncate(filepath.Join(b.root, "big", n), 5<<30)
	}
	if c, o := b.pick("ada", "", "big/parta.bin", "big/partb.bin"); c != 413 || !strings.Contains(o["error"].(string), "Transfers") {
		t.Errorf("too large: %d %v", c, o)
	}

	if rec := b.fetch("ada", "/api/kb/download-items/nope"); rec.Code != 404 {
		t.Errorf("an unknown id: %d", rec.Code)
	}
}

// Items of a library on another system are listed and read through it, as
// the viewer, and picks across libraries (All) go into one zip.
func TestASelectionReadsEachLibraryAsTheViewer(t *testing.T) {
	b := newPartsBed(t)
	os.WriteFile(filepath.Join(b.root, "main.txt"), []byte("main"), 0o644)
	stub := &zipStub{remoteStub: remoteStub{files: map[string][]byte{"one.txt": []byte("one"), "docs/two.txt": []byte("two")}}, dirs: map[string][]Entry{
		"":     {{Name: "one.txt", Type: "file", Size: 3}, {Name: "docs", Type: "dir"}},
		"docs": {{Name: "two.txt", Type: "file", Size: 3}},
	}}
	old := LibraryResolver
	LibraryResolver = stub
	defer func() { LibraryResolver = old }()

	c, o := b.pick("ada", "library=far", "one.txt", "docs")
	if c != 200 || o["files"] != float64(2) {
		t.Fatalf("far: %d %v", c, o)
	}
	got := zipEntries(t, b.fetch("ada", "/api/kb/download-items/"+o["id"].(string)).Body.Bytes())
	if names(got) != "docs/two.txt one.txt" || got["docs/two.txt"] != "two" {
		t.Errorf("far zip %q", names(got))
	}
	if c, o := b.pick("ada", "library=far", "one.txt"); c != 200 || o["file"] != true {
		t.Errorf("one far file: %d %v", c, o)
	}
	if c, o := b.pick("ada", "library=far", "missing.txt", "one.txt"); c != 404 {
		t.Errorf("missing far file: %d %v", c, o)
	}
}
