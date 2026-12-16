package embed

import (
	"database/sql"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// ftsFolder is folder with the words table the text phase writes.
func ftsFolder(t *testing.T, docs []doc) string {
	t.Helper()
	root := t.TempDir()
	qs := []string{"CREATE VIRTUAL TABLE words USING fts5(tinode UNINDEXED, fname UNINDEXED, wordf)"}
	for _, d := range docs {
		qs = append(qs, fmt.Sprintf("INSERT INTO words VALUES (%s, %s, %s)", sqlStr(d.ino), sqlStr(d.name), sqlStr(d.text)))
	}
	execAll(t, db(root), qs...)
	return root
}

// A sync's pass takes the kept passages of a file whose words row its
// folder kept, past a lower limit less those beyond it, and reads and cuts
// only a file whose passages lost a hash (ForgetPassages,
// ForgetAllPassages), whose inode changed, or whose passages stop short of
// the limit. The passages and vectors are a whole write's of the files'
// texts. A file's words are changed here under passages that keep their
// hash, as the text phase never leaves them, to see which are read.
func TestASyncCutsOnlyTheFilesWhoseWordsChanged(t *testing.T) {
	sqlite3 := gufiSqlite3(t)
	cache := filepath.Join(t.TempDir(), "cache.db")
	pass := func(root, sqlite3 string, previous bool, limit int) (PassResult, string) {
		t.Helper()
		var out strings.Builder
		res, err := Pass(t.Context(), PassOptions{Index: root, NoRecurse: true, Backend: "lembed", Model: "/nonexistent.gguf",
			GufiSqlite3: sqlite3, Cache: cache, Scratch: t.TempDir(), Out: &out, Err: &out, Jobs: 2, MaxChunks: limit, PreviousVectors: previous})
		if err != nil || res.Errors > 0 {
			t.Fatalf("%+v %v\n%s", res, err, out.String())
		}
		return res, out.String()
	}
	whole := func(docs []doc, limit int) string {
		t.Helper()
		root := ftsFolder(t, docs)
		pass(root, sqlite3, false, limit)
		return vectorState(t, db(root))
	}
	// rewrite replaces d's words row as the text phase does.
	rewrite := func(root string, d doc) {
		t.Helper()
		c, err := sql.Open("sqlite", db(root))
		if err != nil {
			t.Fatal(err)
		}
		defer c.Close()
		tx, err := c.Begin()
		if err != nil {
			t.Fatal(err)
		}
		defer tx.Rollback()
		for _, q := range []struct {
			q    string
			args []any
		}{
			{"DELETE FROM words WHERE fname = ?", []any{d.name}},
			{"INSERT INTO words VALUES (?, ?, ?)", []any{d.ino, d.name, d.text}},
		} {
			if _, err := tx.Exec(q.q, q.args...); err != nil {
				t.Fatal(err)
			}
		}
		if err := ForgetPassages(tx, []string{d.name}); err != nil {
			t.Fatal(err)
		}
		if err := tx.Commit(); err != nil {
			t.Fatal(err)
		}
	}
	tamper := func(root, name string) {
		t.Helper()
		execAll(t, db(root), "UPDATE words_content SET c2 = "+sqlStr(paper("tampered "+name))+" WHERE c1 = "+sqlStr(name))
	}
	tampered := func(docs []doc, names ...string) []doc {
		out := slices.Clone(docs)
		for i := range out {
			if slices.Contains(names, out[i].name) {
				out[i].text = paper("tampered " + out[i].name)
			}
		}
		return out
	}
	now := slices.Clone(shelf)
	now[2].text = paper("bandicoot")
	fill(t, cache, shelf)
	fill(t, cache, now)
	fill(t, cache, tampered(shelf, "a.txt", "b.txt", "c.txt", "d.txt"))
	synced := ftsFolder(t, shelf)
	pass(synced, sqlite3, false, 4)

	// c.txt rewritten: its passages and vectors in place; a.txt's from
	// those kept.
	tamper(synced, "a.txt")
	rewrite(synced, now[2])
	if res, out := pass(synced, sqlite3, true, 4); res.Updated != 1 || !strings.Contains(out, "updated in place: 1 directory tables, 4 vectors") {
		t.Fatalf("a text rewritten: %+v\n%s", res, out)
	}
	if a, b := vectorState(t, db(synced)), whole(now, 4); a != b {
		t.Fatalf("a text rewritten:\n%s\nwant a whole write's\n%s", a, b)
	}

	// b.txt a copy under a new inode: cut again, its vectors as they were
	// (no gufi_sqlite3 to write any).
	now[1].ino = "22"
	rewrite(synced, now[1])
	if res, out := pass(synced, "/nonexistent", true, 4); res.Updated != 1 || !strings.Contains(out, "updated in place: 1 directory tables, 0 vectors") {
		t.Fatalf("a copy: %+v\n%s", res, out)
	}
	if a, b := vectorState(t, db(synced)), whole(now, 4); a != b {
		t.Fatalf("a copy:\n%s\nwant a whole write's\n%s", a, b)
	}

	// d.txt's inode changed under passages that kept their hash.
	now[3].ino = "24"
	tamper(synced, "d.txt")
	execAll(t, db(synced), "UPDATE words_content SET c0 = '24' WHERE c1 = 'd.txt'")
	pass(synced, sqlite3, true, 4)
	if a, b := vectorState(t, db(synced)), whole(tampered(now, "d.txt"), 4); a != b {
		t.Fatalf("an inode changed:\n%s\nwant a whole write's\n%s", a, b)
	}
	now = tampered(now, "d.txt")

	// A lower limit: the first two of each file's kept passages.
	pass(synced, sqlite3, true, 2)
	if a, b := vectorState(t, db(synced)), whole(now, 2); a != b {
		t.Fatalf("a lower limit:\n%s\nwant a whole write's\n%s", a, b)
	}
	// The limit raised again: two passages stop short of four, so every
	// file is read and cut, a.txt's tampered text with them.
	pass(synced, sqlite3, true, 4)
	now = tampered(now, "a.txt")
	if a, b := vectorState(t, db(synced)), whole(now, 4); a != b {
		t.Fatalf("a higher limit:\n%s\nwant a whole write's\n%s", a, b)
	}

	// One of b.txt's passages without its hash: all of b.txt is cut again.
	tamper(synced, "b.txt")
	execAll(t, db(synced), "UPDATE gchunks SET h = NULL WHERE fname = 'b.txt' AND seq = 1")
	pass(synced, sqlite3, true, 4)
	now = tampered(now, "b.txt")
	if a, b := vectorState(t, db(synced)), whole(now, 4); a != b {
		t.Fatalf("a passage without its hash:\n%s\nwant a whole write's\n%s", a, b)
	}

	// Every passage forgotten: every file read and cut.
	tamper(synced, "c.txt")
	sc, err := sql.Open("sqlite", db(synced))
	if err != nil {
		t.Fatal(err)
	}
	defer sc.Close()
	tx, err := sc.Begin()
	if err != nil {
		t.Fatal(err)
	}
	if err := ForgetAllPassages(tx); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	sc.Close()
	pass(synced, sqlite3, true, 4)
	now = tampered(now, "c.txt")
	if a, b := vectorState(t, db(synced)), whole(now, 4); a != b {
		t.Fatalf("all forgotten:\n%s\nwant a whole write's\n%s", a, b)
	}
}
