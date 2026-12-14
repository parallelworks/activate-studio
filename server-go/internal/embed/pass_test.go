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
			part = append(part, pend{h: h, db: i, cid: int64(j + 1)})
		}
	}
	if len(part) != len(want) || len(want) < 4 {
		t.Fatalf("chunkDB wrote %d passages, want %d (at least 4)", len(part), len(want))
	}

	texts, got, errs := pendingTexts(dbs, "m", OfflineWindow(), part)
	if len(errs) > 0 || !slices.Equal(texts, want) || !samePend(got, part) {
		t.Fatalf("pendingTexts = %d texts, %d entries, errors %v; want the %d passages chunkDB wrote", len(texts), len(got), errs, len(want))
	}

	db, err := sql.Open("sqlite", dbs[0])
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("UPDATE gchunks SET ctext = 'indexed again' WHERE cid = 2; DELETE FROM gchunks WHERE cid = 3"); err != nil {
		t.Fatal(err)
	}
	db.Close()
	if part[2].db != 0 {
		t.Fatalf("the first folder has %d passages, want at least 3", slices.IndexFunc(part, func(p pend) bool { return p.db != 0 }))
	}
	texts, got, errs = pendingTexts(dbs, "m", OfflineWindow(), part)
	others, otherTexts := slices.Delete(slices.Clone(part), 1, 3), slices.Delete(slices.Clone(want), 1, 3)
	if len(errs) != 2 || !strings.Contains(errs[0], dbs[0]) || !strings.Contains(errs[1], dbs[0]) || !slices.Equal(texts, otherTexts) || !samePend(got, others) {
		t.Fatalf("after a passage changed and one went: %d texts, %d entries, errors %v; want every other passage", len(texts), len(got), errs)
	}
}

// samePend is got and want's hashes and locations, in order: pend carries
// a slice now, so it is not comparable.
func samePend(got, want []pend) bool {
	if len(got) != len(want) {
		return false
	}
	for i, g := range got {
		if g.h != want[i].h || g.db != want[i].db || g.cid != want[i].cid {
			return false
		}
	}
	return true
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

// A folder's passages are numbered in file-name order whatever order its
// words rows were inserted in, so a synced folder (whose rewritten rows sit
// after the ones it kept) gets the passages a full build gives.
func TestChunkDBNumbersPassagesInNameOrder(t *testing.T) {
	texts := map[string]string{
		"a.txt": strings.Repeat("the quokka keeps field notes on the numbat. ", 80),
		"b.md":  "a short note on the wombat",
		"c.txt": strings.Repeat("a third file about delta rivers and their silt. ", 60),
	}
	dump := func(order ...string) string {
		t.Helper()
		f := filepath.Join(t.TempDir(), "db.db")
		db, err := sql.Open("sqlite", f)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec("CREATE VIRTUAL TABLE words USING fts5(tinode UNINDEXED, fname UNINDEXED, wordf)"); err != nil {
			t.Fatal(err)
		}
		for i, name := range order {
			if _, err := db.Exec("INSERT INTO words (tinode, fname, wordf) VALUES (?, ?, ?)", fmt.Sprint(10+i), name, texts[name]); err != nil {
				t.Fatal(err)
			}
		}
		db.Close()
		if _, _, err := chunkDB(f, "m", PassOptions{MaxChunks: 12}); err != nil {
			t.Fatal(err)
		}
		db, err = sql.Open("sqlite", f)
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		rows, err := db.Query("SELECT cid, fname, seq, ctext, h FROM gchunks ORDER BY cid")
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		var b strings.Builder
		for rows.Next() {
			var cid, seq int
			var fname, ctext, h string
			if err := rows.Scan(&cid, &fname, &seq, &ctext, &h); err != nil {
				t.Fatal(err)
			}
			fmt.Fprintf(&b, "%d %s %d %s %q\n", cid, fname, seq, h, ctext)
		}
		return b.String()
	}
	want := dump("a.txt", "b.md", "c.txt")
	if !strings.HasPrefix(want, "1 a.txt 0 ") || !strings.Contains(want, " a.txt 1 ") || !strings.Contains(want, " c.txt 1 ") {
		t.Fatalf("passages:\n%s", want)
	}
	for _, order := range [][]string{{"c.txt", "a.txt", "b.md"}, {"b.md", "c.txt", "a.txt"}} {
		if got := dump(order...); got != want {
			t.Fatalf("rows inserted %v:\n%s\nwant\n%s", order, got, want)
		}
	}
}
