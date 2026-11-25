package embed

import (
	"database/sql"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	_ "modernc.org/sqlite"
)

func TestPendingTextsReadsBackWhatChunkDBWrote(t *testing.T) {
	dir := t.TempDir()
	files := [][]string{
		{strings.Repeat("überlange Wörter and plain words ", 300), "a short file"},
		{"another folder's only file"},
	}
	var dbs, want []string
	var part []pend
	for i, texts := range files {
		f := filepath.Join(dir, fmt.Sprintf("d%d.db", i))
		db, err := sql.Open("sqlite", f)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec("CREATE TABLE words (tinode TEXT, fname TEXT, wordf TEXT)"); err != nil {
			t.Fatal(err)
		}
		for k, x := range texts {
			if _, err := db.Exec("INSERT INTO words VALUES (?, ?, ?)", fmt.Sprint(k), fmt.Sprintf("f%d.txt", k), x); err != nil {
				t.Fatal(err)
			}
			for _, c := range Chunk(indexText(x), 12) {
				want = append(want, headRunes(c, embedCap))
			}
		}
		db.Close()
		dbs = append(dbs, f)
		_, hs, err := chunkDB(f, "m", PassOptions{MaxChunks: 12})
		if err != nil {
			t.Fatal(err)
		}
		for j, h := range hs {
			part = append(part, pend{h, i, int64(j + 1)})
		}
	}
	if len(part) != len(want) || len(want) < 4 {
		t.Fatalf("chunkDB wrote %d passages, want %d (at least 4)", len(part), len(want))
	}

	texts, got, errs := pendingTexts(dbs, "m", part)
	if len(errs) > 0 || !slices.Equal(texts, want) || !slices.Equal(got, part) {
		t.Fatalf("pendingTexts = %d texts, %d entries, errors %v; want the %d passages chunkDB wrote", len(texts), len(got), errs, len(want))
	}

	db, err := sql.Open("sqlite", dbs[0])
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("UPDATE gchunks SET ctext = 'indexed again' WHERE cid = 2"); err != nil {
		t.Fatal(err)
	}
	db.Close()
	texts, got, errs = pendingTexts(dbs, "m", part)
	n0 := len(part) - 1
	if len(errs) != 1 || !strings.Contains(errs[0], dbs[0]) || !slices.Equal(texts, want[n0:]) || !slices.Equal(got, part[n0:]) {
		t.Fatalf("after a passage changed: %d texts, %d entries, errors %v; want only the other folder's passage", len(texts), len(got), errs)
	}
}

func TestChunkDBKeepsNoChunksWhereThereAreNone(t *testing.T) {
	const stub = "CREATE VIEW words AS SELECT NULL AS tinode, NULL AS fname, NULL AS wordf, NULL AS words, NULL AS rank WHERE 0;"
	const old = "CREATE TABLE gchunks (cid INTEGER PRIMARY KEY, tinode TEXT, fname TEXT, seq INTEGER, ctext TEXT, h TEXT);"
	for _, c := range []struct {
		name, setup string
		table       bool
	}{
		{"no text", stub + old, false},
		{"no words at all", old, false},
		{"no text, vectors before", stub + old + "CREATE TABLE gvec (cid INTEGER);", true},
		{"text", "CREATE TABLE words (tinode TEXT, fname TEXT, wordf TEXT); INSERT INTO words VALUES ('1', 'a.txt', 'a few words to embed');", true},
	} {
		f := filepath.Join(t.TempDir(), "db.db")
		db, err := sql.Open("sqlite", f)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(c.setup); err != nil {
			t.Fatal(err)
		}
		db.Close()
		_, hs, err := chunkDB(f, "m", PassOptions{MaxChunks: 12})
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if (len(hs) > 0) != (c.name == "text") {
			t.Errorf("%s: %d passages", c.name, len(hs))
		}
		db, err = sql.Open("sqlite", f)
		if err != nil {
			t.Fatal(err)
		}
		var n int
		db.QueryRow("SELECT count(*) FROM sqlite_master WHERE name = 'gchunks'").Scan(&n)
		db.Close()
		if (n == 1) != c.table {
			t.Errorf("%s: gchunks there %v, want %v", c.name, n == 1, c.table)
		}
	}
}
