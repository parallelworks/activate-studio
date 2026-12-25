package index

import (
	"bytes"
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/posixaccess"
)

// raw reports whether an index database's bytes hold s, deleted or not.
func raw(t *testing.T, db, s string) bool {
	t.Helper()
	b, err := os.ReadFile(db)
	if err != nil {
		t.Fatal(err)
	}
	return bytes.Contains(b, []byte(s))
}

// plain writes 60 files in dir with enough text that a small one beside
// them is a small part of the folder's.
func plain(t *testing.T, dir string) {
	t.Helper()
	for i := range 60 {
		var b bytes.Buffer
		for j := range 600 {
			fmt.Fprintf(&b, "word%dx%d ", i, j)
		}
		p := filepath.Join(dir, fmt.Sprintf("plain%d.md", i))
		write(t, p, b.String())
		os.Chmod(p, 0o644)
	}
}

// The words of a file made its owner's alone leave the database's bytes at
// the next sync, however small a part of the folder's text they are; so do
// those taken out of a file.
func TestRemovedWordsLeaveTheDatabase(t *testing.T) {
	f := withAccess(t, map[string]os.FileMode{"": 0o755, "alpha": 0o755})
	at := func(name string) string { return filepath.Join(f.kb, "alpha", name) }
	plain(t, filepath.Join(f.kb, "alpha"))
	write(t, at("mine.md"), "qzjvwallaby is for its owner\n")
	write(t, at("edited.md"), "here is kxwqwalrus too\n")
	for _, e := range []string{"mine.md", "edited.md"} {
		os.Chmod(at(e), 0o644)
	}
	sync := func() { f.ix.Sweep(context.Background(), func(string) {}) }
	sync()
	db := filepath.Join(f.ix.P.GufiIndex, "alpha", "db.db")
	if !raw(t, db, "qzjvwallaby") || !raw(t, db, "kxwqwalrus") {
		t.Fatal("the words are not in the database to begin with")
	}
	os.Chmod(at("mine.md"), 0o600)
	sync()
	if raw(t, db, "qzjvwallaby") {
		t.Error("the words of a file its owner closed are still in the database")
	}
	write(t, at("edited.md"), "here is nothing\n")
	sync()
	if raw(t, db, "kxwqwalrus") {
		t.Error("a word taken out of a file is still in the database")
	}
	if got := len(words(t, db)); got != 62 {
		t.Errorf("%d files with text", got)
	}
}

// So do the passages a file was cut into for search by meaning, which the
// text phase keeps for the phase after it.
func TestRemovedPassagesLeaveTheDatabase(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "kb")
	os.MkdirAll(src, 0o755)
	os.Chmod(src, 0o755)
	plain(t, src)
	write(t, filepath.Join(src, "mine.md"), "qzjvwallaby is for its owner\n")
	os.Chmod(filepath.Join(src, "mine.md"), 0o644)
	index := func(name string) string {
		p := filepath.Join(dir, name)
		os.MkdirAll(p, 0o755)
		sqlExec(t, filepath.Join(p, "db.db"), "CREATE TABLE entries (name TEXT)")
		return p
	}
	was, now := index("was"), index("now")
	o := WordsOptions{KBRoot: src, Index: was, Cache: filepath.Join(dir, "cache"), Jobs: 1, Mirror: &posixaccess.Mirror{Src: src}}
	if _, err := WriteWords(context.Background(), o); err != nil {
		t.Fatal(err)
	}
	// Words in one segment, as a sync before this one left them.
	sqlExec(t, filepath.Join(was, "db.db"), "INSERT INTO words(words) VALUES ('optimize')", "CREATE TABLE gchunks (cid INTEGER PRIMARY KEY, tinode TEXT, fname TEXT, seq INTEGER, ctext TEXT, h TEXT)",
		"CREATE TABLE gvecmodel (model TEXT)", "INSERT INTO gchunks VALUES (1, '1', 'mine.md', 0, 'qzjvwallaby is for its owner', 'h1'), (2, '2', 'plain1.md', 0, 'word1x1', 'h2')")
	os.Chmod(filepath.Join(src, "mine.md"), 0o600)
	o.Index, o.Previous, o.KeepVectors = now, was, true
	res, err := WriteWords(context.Background(), o)
	if err != nil || res.Files != 60 || res.Kept != 60 {
		t.Fatalf("%+v %v", res, err)
	}
	if raw(t, filepath.Join(now, "db.db"), "qzjvwallaby") {
		t.Error("a passage of a file its owner closed is still in the database")
	}
}

func sqlExec(t *testing.T, file string, qs ...string) {
	t.Helper()
	db, err := sql.Open("sqlite", "file:"+file)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, q := range qs {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
}

func sqlOne(t *testing.T, file string, to any, q string) {
	t.Helper()
	db, err := sql.Open("sqlite", "file:"+file+"?mode=ro")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := db.QueryRow(q).Scan(to); err != nil {
		t.Fatal(err)
	}
}
