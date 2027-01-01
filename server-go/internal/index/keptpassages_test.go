//go:build unix

package index

import (
	"database/sql"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

// A sync's text phase clears the hash of each kept passage of a file whose
// words row it writes anew, for a changed text or a new inode, and leaves
// every other passage as it was; a folder whose words are written whole in
// place clears every hash.
func TestKeptWordsForgetThePassagesOfTextWrittenAnew(t *testing.T) {
	if !haveGufi() {
		t.Skipf("no GUFI in %s", gufiBin)
	}
	dir := t.TempDir()
	kb, cache := filepath.Join(dir, "kb"), filepath.Join(dir, "extract")
	for _, n := range []string{"a", "b", "c"} {
		write(t, filepath.Join(kb, "d", n+".txt"), paperOn("animal "+n))
	}
	// Enough words that the two papers written anew stay under a twentieth
	// of the words index: past it the graft optimizes and drops the passages.
	write(t, filepath.Join(kb, "d", "bulk.txt"), bulkOf("zq", 100000))
	n := 0
	tree := func() string {
		t.Helper()
		n++
		out := filepath.Join(dir, fmt.Sprint("ix", n))
		os.MkdirAll(out, 0o755)
		if b, err := exec.Command(filepath.Join(gufiBin, "gufi_dir2index"), "-x", kb, out).CombinedOutput(); err != nil {
			t.Fatalf("gufi_dir2index: %v %s", err, b)
		}
		return filepath.Join(out, "kb")
	}
	words := func(root, previous string) WordsResult {
		t.Helper()
		res, err := WriteWords(t.Context(), WordsOptions{KBRoot: kb, Index: root, Cache: cache, Jobs: 1, Previous: previous, KeepVectors: true})
		if err != nil {
			t.Fatal(err)
		}
		return res
	}
	db := func(root string) string { return filepath.Join(root, "d", "db.db") }
	passages := func(root string) string {
		t.Helper()
		return readOnly(t, db(root), "SELECT * FROM gchunks ORDER BY cid")
	}

	live := tree()
	words(live, "")
	c, err := sql.Open("sqlite", db(live))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.Exec("CREATE TABLE gchunks (cid INTEGER PRIMARY KEY, tinode TEXT, fname TEXT, seq INTEGER, ctext TEXT, h TEXT)"); err != nil {
		t.Fatal(err)
	}
	cid := 0
	for _, n := range []string{"a", "b", "c"} {
		for seq := range 2 {
			cid++
			if _, err := c.Exec("INSERT INTO gchunks VALUES (?, '1', ?, ?, ?, ?)", cid, n+".txt", seq, fmt.Sprintf("passage %d of %s", seq, n), fmt.Sprintf("h%d", cid)); err != nil {
				t.Fatal(err)
			}
		}
	}
	c.Close()
	before := passages(live)

	time.Sleep(20 * time.Millisecond)
	write(t, filepath.Join(kb, "d", "b.txt"), paperOn("animal b, edited"))
	cp := filepath.Join(kb, "d", "c.txt")
	text, _ := os.ReadFile(cp)
	write(t, cp+".new", string(text))
	if err := os.Rename(cp+".new", cp); err != nil {
		t.Fatal(err)
	}
	synced := tree()
	if res := words(synced, live); res.Kept != 2 {
		t.Fatalf("kept %d rows, want 2 (a.txt, bulk.txt)", res.Kept)
	}
	want := ""
	cid = 0
	for _, n := range []string{"a", "b", "c"} {
		for seq := range 2 {
			cid++
			var h any = fmt.Sprintf("h%d", cid)
			if n != "a" {
				h = nil
			}
			want += fmt.Sprintf("%#v\n", []any{int64(cid), "1", n + ".txt", int64(seq), fmt.Sprintf("passage %d of %s", seq, n), h})
		}
	}
	if a := passages(synced); a != want {
		t.Fatalf("the kept passages:\n%s\nwant\n%s", a, want)
	}
	if a := passages(live); a != before {
		t.Fatalf("the previous index's passages changed:\n%s\nwant\n%s", a, before)
	}

	// The words written whole in place: no hash left, the rest as it was.
	words(live, "")
	if a := readOnly(t, db(live), "SELECT count(*), count(h) FROM gchunks"); a != "[]interface {}{6, 0}\n" {
		t.Fatalf("written whole: %s", a)
	}
	if a, b := readOnly(t, db(live), "SELECT cid, tinode, fname, seq, ctext FROM gchunks ORDER BY cid"), readOnly(t, db(synced), "SELECT cid, tinode, fname, seq, ctext FROM gchunks ORDER BY cid"); a != b {
		t.Fatalf("written whole:\n%s\nwant\n%s", a, b)
	}
}
