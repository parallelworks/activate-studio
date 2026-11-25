package index

import (
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestAFolderWithNoTextHasAnEmptyWordsTable(t *testing.T) {
	kb, index := t.TempDir(), t.TempDir()
	cache := filepath.Join(t.TempDir(), "extract")
	put := func(rel, text string) {
		p := filepath.Join(kb, rel)
		os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	put("text/a.txt", "quokka")
	put("bin/x.dat", "\x00\x01\x02")
	os.MkdirAll(filepath.Join(kb, "empty"), 0o755)
	for _, d := range []string{"text", "bin", "empty"} {
		os.MkdirAll(filepath.Join(index, d), 0o755)
		os.WriteFile(filepath.Join(index, d, "db.db"), nil, 0o644)
	}
	open := func(rel string) *sql.DB {
		h, err := sql.Open("sqlite", filepath.Join(index, rel, "db.db"))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { h.Close() })
		return h
	}
	objects := func(rel string) string {
		rows, err := open(rel).Query("SELECT type || ' ' || name FROM sqlite_master WHERE name LIKE 'words%' ORDER BY name")
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		var out []string
		for rows.Next() {
			var s string
			rows.Scan(&s)
			out = append(out, s)
		}
		return strings.Join(out, ", ")
	}
	const table = "table words, table words_config, table words_content, table words_data, table words_docsize, table words_idx"
	found := func(rel, word string) int {
		h := open(rel)
		var n int
		if err := h.QueryRow("SELECT count(*) FROM words WHERE words MATCH ?", word).Scan(&n); err != nil {
			t.Fatalf("%s: %v", rel, err)
		}
		rows, err := h.Query("SELECT bm25(words), snippet(words, 2, '[', ']', ' … ', 12), tinode, fname FROM words WHERE wordf MATCH ? ORDER BY bm25(words)", word)
		if err != nil {
			t.Fatalf("%s: %v", rel, err)
		}
		rows.Close()
		return n
	}
	write := func() {
		t.Helper()
		if _, err := WriteWords(t.Context(), WordsOptions{KBRoot: kb, Index: index, Cache: cache, Jobs: 1}); err != nil {
			t.Fatal(err)
		}
	}

	write()
	for rel, want := range map[string]string{"text": table, "bin": "table words", "empty": "table words"} {
		if got := objects(rel); got != want {
			t.Errorf("%s: %s, want %s", rel, got, want)
		}
	}
	if found("text", "quokka") != 1 || found("bin", "quokka") != 0 || found("empty", "quokka") != 0 {
		t.Fatal("quokka should be found in text only")
	}

	put("bin/n.txt", "narwhal")
	os.Remove(filepath.Join(kb, "text", "a.txt"))
	write()
	if got := objects("bin"); got != table {
		t.Errorf("bin after text came: %s", got)
	}
	if got := objects("text"); got != "table words" {
		t.Errorf("text after its text went: %s", got)
	}
	if found("bin", "narwhal") != 1 || found("text", "quokka") != 0 {
		t.Fatal("narwhal should be found in bin, quokka nowhere")
	}

	// The provenance cleanup and a Studio from before the stub (which drops
	// words as a table, then makes the fts5 table) both run on it.
	h := open("text")
	if _, err := h.Exec(cleanSQL); err != nil {
		t.Fatalf("cleanup on the stub: %v", err)
	}
	if _, err := h.Exec("DROP TABLE IF EXISTS words; CREATE VIRTUAL TABLE words USING fts5(tinode UNINDEXED, fname UNINDEXED, wordf)"); err != nil {
		t.Fatalf("an earlier Studio's re-index: %v", err)
	}
	if got := objects("text"); got != table {
		t.Errorf("text after an earlier Studio's re-index: %s", got)
	}
}
