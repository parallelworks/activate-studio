package gufi

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// An endpoint model's vectors (studio_vectors) give each file found its
// own nearest passages too, each passage once though it has two windows,
// while the folder's nearest two are of two files.
func TestEndpointModelGivesEachFilesPassages(t *testing.T) {
	bin := gufiBin(t)
	if out, err := exec.Command(filepath.Join(bin, "gufi_sqlite3"), ":memory:", "SELECT vec_version();").CombinedOutput(); err != nil || strings.Contains(string(out), "Error") {
		t.Skip("no gufi_sqlite3 with sqlite-vec")
	}
	top := t.TempDir()
	src := filepath.Join(top, "notes")
	os.MkdirAll(src, 0o755)
	files := []string{"fen.txt", "moor.txt"}
	text := func(f string, c int) string {
		return fmt.Sprintf("Note %s, line %d: the count by the water rose after visit %d.", f, c, c+1)
	}
	for _, f := range files {
		os.WriteFile(filepath.Join(src, f), []byte(f), 0o644)
	}
	idx := filepath.Join(top, "idx")
	if out, err := exec.Command(filepath.Join(bin, "gufi_dir2index"), "-x", src, idx).CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	root := filepath.Join(idx, "notes")
	stmts := []string{
		"CREATE TABLE gchunks (cid INTEGER PRIMARY KEY, tinode TEXT, fname TEXT, seq INTEGER, ctext TEXT, h TEXT);",
		"CREATE TABLE studio_vectors (cid INTEGER NOT NULL, model TEXT NOT NULL, part INTEGER NOT NULL, dims INTEGER NOT NULL, v BLOB NOT NULL, PRIMARY KEY (cid, model, part));",
	}
	for i, f := range files {
		for c := 0; c < 8; c++ {
			stmts = append(stmts,
				fmt.Sprintf("INSERT INTO gchunks (tinode, fname, seq, ctext, h) SELECT inode, name, %d, %s, '' FROM entries WHERE name = %s;", c, q(text(f, c)), q(f)),
				// Two windows of each passage, the second farther.
				fmt.Sprintf("INSERT INTO studio_vectors VALUES ((SELECT max(cid) FROM gchunks), 'endpoint-model', 0, 4, X'%s');", angleHex(4, float64(c)*0.1+float64(i)*0.03)),
				fmt.Sprintf("INSERT INTO studio_vectors VALUES ((SELECT max(cid) FROM gchunks), 'endpoint-model', 1, 4, X'%s');", angleHex(4, 1+float64(c)*0.1)))
		}
	}
	if out, err := exec.Command(filepath.Join(bin, "gufi_sqlite3"), filepath.Join(root, "db.db"), strings.Join(stmts, "\n")).CombinedOutput(); err != nil || strings.Contains(string(out), "Error") {
		t.Fatalf("%v %s", err, out)
	}
	vecs := []QueryVector{{Pattern: "endpoint-model", Hex: angleHex(4, 0), K: 2}}
	walk := func(passages int) []SearchHit {
		lim := WalkLimits{Names: 5, Paths: 5, Words: 10, WordsPerDir: 10, Vectors: 10, VectorsPerDir: 3, StudioVectors: true, Passages: passages, PassageFiles: 20}
		res, err := NewLocal(bin).Exec(context.Background(), Command{Tool: ToolQuery, Args: append(append([]string{"-n", "1", "-d", Delim, "--no-print-sql-on-err"}, OnePassStages("zzz", lim, []string{root}, vecs, nil)...), root)})
		if err != nil {
			t.Fatal(err)
		}
		if strings.TrimSpace(res.Stderr) != "" {
			t.Errorf("stderr: %s", res.Stderr)
		}
		return FuseRows(WalkRows(string(res.Stdout), []string{root}, []string{root}), nil, 10)
	}
	one, five := walk(1), walk(5)
	if len(one) != 2 || len(five) != 2 {
		t.Fatalf("hits: %+v %+v", one, five)
	}
	for i, h := range five {
		if h.Path != one[i].Path {
			t.Errorf("hit %d: %s, with one %s", i, h.Path, one[i].Path)
		}
		// All 8, nearest first. With no words row a chunk's place in the
		// text is not known: one after the file's first may start within
		// a word, and is shown from its second. The file's whole text was
		// not looked at: it is not one with no more.
		h.QuotePassages(nil, 8)
		var want []string
		for c := 0; c < 8; c++ {
			w := text(h.Name, c)
			if c > 0 {
				w = w[strings.Index(w, " ")+1:]
			}
			want = append(want, w)
		}
		if !reflect.DeepEqual(h.Passages, want) || h.PassagesAll {
			t.Errorf("%s: %q (all %v)\nwant %q", h.Name, h.Passages, h.PassagesAll, want)
		}
	}
}
