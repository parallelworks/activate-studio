package index

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const downmarkHeader = "<!-- extracted by downmark 0.10.0 -->"

func wordsTable(t *testing.T, dir string, rows []string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", "file:"+filepath.Join(dir, "db.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec("CREATE TABLE entries (name TEXT)"); err != nil {
		t.Fatal(err)
	}
	if rows == nil {
		return
	}
	if _, err := db.Exec("CREATE VIRTUAL TABLE words USING fts5(tinode UNINDEXED, fname UNINDEXED, wordf)"); err != nil {
		t.Fatal(err)
	}
	for i, text := range rows {
		if _, err := db.Exec("INSERT INTO words VALUES (?, ?, ?)", i, fmt.Sprint("f", i), text); err != nil {
			t.Fatal(err)
		}
	}
}

func allWordsUnder(t *testing.T, root string) []string {
	t.Helper()
	var out []string
	filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
		if err == nil && d.Name() == "db.db" {
			db, _ := sql.Open("sqlite", "file:"+p+"?mode=ro")
			defer db.Close()
			var one int
			if db.QueryRow("SELECT 1 FROM sqlite_master WHERE name = 'words'").Scan(&one) == nil {
				for _, w := range words(t, p) {
					out = append(out, w[2])
				}
			}
		}
		return nil
	})
	slices.Sort(out)
	return out
}

func TestCleanIndexedText(t *testing.T) {
	root := t.TempDir()
	wordsTable(t, root, []string{downmarkHeader + "\n\nalpha text", "beta text"})
	wordsTable(t, filepath.Join(root, "a"), nil)
	wordsTable(t, filepath.Join(root, "a", "b"), []string{"<!-- extracted by downmark 0.10.0 (no OCR) -->\n\ngamma", downmarkHeader})
	if !TextCleanNeeded(root) {
		t.Fatal("an unmarked index does not need cleaning")
	}
	dbs, rows, err := CleanIndexedText(root, func() bool { return false })
	if err != nil || dbs != 3 || rows != 2 {
		t.Fatalf("dbs %d rows %d err %v; a header with no text after it is left for the reader to drop", dbs, rows, err)
	}
	if got, want := allWordsUnder(t, root), []string{downmarkHeader, "alpha text", "beta text", "gamma"}; !slices.Equal(got, want) {
		t.Errorf("words %q, want %q", got, want)
	}
	if err := MarkTextClean(root); err != nil {
		t.Fatal(err)
	}
	if TextCleanNeeded(root) {
		t.Error("still needs cleaning once marked")
	}
}

func TestAnOldIndexIsTidiedAtItsNextSyncOnce(t *testing.T) {
	f := newFixture(t)
	_, body, _ := f.do("POST", "/api/index/build", map[string]any{})
	if job := f.finished(int(body["id"].(float64))); job.State != "done" {
		t.Fatalf("build %s: %v", job.State, job.Error)
	}
	root := f.ix.P.GufiIndex
	if TextCleanNeeded(root) {
		t.Fatal("a build leaves its index needing a clean")
	}
	// As an earlier Studio wrote it: the line at the start of a row, and no mark.
	db, err := sql.Open("sqlite", "file:"+filepath.Join(root, "db.db"))
	if err != nil {
		t.Fatal(err)
	}
	r, err := db.Exec("UPDATE words SET wordf = ? || char(10) || char(10) || wordf WHERE fname = 'README.md'", downmarkHeader)
	db.Close()
	if n, _ := r.RowsAffected(); err != nil || n != 1 {
		t.Fatalf("%d rows: %v", n, err)
	}
	os.Remove(filepath.Join(root, textCleanMark))

	if _, body, _ = f.do("POST", "/api/index/sweep", nil); len(body["changed"].([]any)) != 0 {
		t.Fatalf("sweep %v", body)
	}
	_, st, _ := f.do("GET", "/api/index/status", nil)
	last := st["last"].(map[string]any)
	if last["state"] != "done" || last["label"] != "Tidying the indexed text" {
		t.Fatalf("last job %v", last)
	}
	if TextCleanNeeded(root) {
		t.Error("not marked clean")
	}
	for _, w := range allWordsUnder(t, root) {
		if strings.HasPrefix(w, "<!--") {
			t.Errorf("still starts with the line: %.60q", w)
		}
	}

	if _, body, _ = f.do("POST", "/api/index/sweep", nil); len(body["changed"].([]any)) != 0 {
		t.Fatalf("second sweep %v", body)
	}
	if _, st, _ = f.do("GET", "/api/index/status", nil); st["last"].(map[string]any)["id"] != last["id"] {
		t.Errorf("the next sync ran a job: %v", st["last"])
	}
}
