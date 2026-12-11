package search

import (
	"database/sql"
	"encoding/binary"
	"encoding/hex"
	"io/fs"
	"math"
	"os/exec"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/gufi"
)

// unitVector leans toward one axis, as hex for a blob: two vectors leaning
// the same way are near each other.
func unitVector(axis int, lean float64) string {
	v := make([]float64, 384)
	for i := range v {
		v[i] = 0.01
	}
	v[axis] = lean
	n := 0.0
	for _, x := range v {
		n += x * x
	}
	n = math.Sqrt(n)
	b := make([]byte, 0, len(v)*4)
	for _, x := range v {
		b = binary.LittleEndian.AppendUint32(b, math.Float32bits(float32(x/n)))
	}
	return hex.EncodeToString(b)
}

// withMeaning gives files of an index the Studio's words (a words table in
// their folders) and vectors (gchunks, gvec and gvecmodel in theirs), as the
// embedding pass leaves them.
func withMeaning(t *testing.T, bin, root string, text, vectors map[string]string) {
	t.Helper()
	var script strings.Builder
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || d.Name() != "db.db" {
			return err
		}
		rel, _ := filepath.Rel(root, filepath.Dir(p))
		key := func(n string) string {
			if rel == "." {
				return n
			}
			return rel + "/" + n
		}
		db, err := sql.Open("sqlite", p)
		if err != nil {
			return err
		}
		defer db.Close()
		rows, err := db.Query("SELECT name, CAST(inode AS TEXT) FROM entries ORDER BY name")
		if err != nil {
			return err
		}
		var names, inodes []string
		for rows.Next() {
			var n, i string
			rows.Scan(&n, &i)
			names, inodes = append(names, n), append(inodes, i)
		}
		rows.Close()
		words := false
		for i, n := range names {
			w, ok := text[key(n)]
			if !ok {
				continue
			}
			if !words {
				if _, err := db.Exec("CREATE VIRTUAL TABLE words USING fts5(tinode UNINDEXED, fname UNINDEXED, wordf)"); err != nil {
					return err
				}
				words = true
			}
			db.Exec("INSERT INTO words VALUES (?, ?, ?)", inodes[i], n, w)
		}
		cid := 0
		for i, n := range names {
			v, ok := vectors[key(n)]
			if !ok {
				continue
			}
			if cid == 0 {
				if _, err := db.Exec("CREATE TABLE gchunks (cid INTEGER PRIMARY KEY, tinode TEXT, fname TEXT, seq INTEGER, ctext TEXT, h TEXT)"); err != nil {
					return err
				}
				script.WriteString("ATTACH '" + strings.ReplaceAll(p, "'", "''") + "' AS d;\nCREATE VIRTUAL TABLE d.gvec USING vec0(cid INTEGER PRIMARY KEY, fp384 float[384]);\n")
			}
			cid++
			db.Exec("INSERT INTO gchunks VALUES (?, ?, ?, 0, ?, 'h')", cid, inodes[i], n, "chunk of "+n)
			script.WriteString("INSERT INTO d.gvec(cid, fp384) VALUES (" + strconv.Itoa(cid) + ", X'" + v + "');\n")
		}
		if cid > 0 {
			script.WriteString("CREATE TABLE d.gvecmodel (model TEXT); INSERT INTO d.gvecmodel VALUES ('minilm-l6-mean-int8');\nDETACH d;\n")
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if script.Len() > 0 {
		cmd := exec.Command(filepath.Join(bin, "gufi_sqlite3"))
		cmd.Stdin = strings.NewReader(script.String())
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("gufi_sqlite3: %v %s", err, out)
		}
	}
}

// Meaning comes from the same walk as names and words, nearest first, each
// file once; a model with no query vector here leaves that step out alone.
func TestMeaningComesFromTheSameWalk(t *testing.T) {
	bin := walkGufi(t)
	if exec.Command(filepath.Join(bin, "gufi_sqlite3"), ":memory:", "SELECT vec_version();").Run() != nil {
		t.Skip("no sqlite-vec in GUFI")
	}
	root := walkIndex(t, bin, "meaning", []string{"x/near.md", "x/far.md", "y/other.md", "z/plain.md"})
	withMeaning(t, bin, root,
		map[string]string{"x/near.md": "one", "x/far.md": "two", "y/other.md": "three"},
		map[string]string{"x/near.md": unitVector(5, 1), "x/far.md": unitVector(200, 1), "y/other.md": unitVector(5, 0.5)})
	e, runner := countsEngine(bin, root)
	lim := gufi.WalkLimits{Names: 10, Paths: 10, Words: 30, WordsPerDir: 10, Vectors: 10, VectorsPerDir: 3, StudioText: true, StudioVectors: true}
	q := unitVector(5, 1)
	before := runner.Stats().Runs
	rows, err := e.WalkSearch(t.Context(), "anything", lim, []string{root}, []gufi.QueryVector{{Pattern: "minilm-l6-mean-int8", Hex: q}, {Pattern: "%all-MiniLM-L6-v2", Hex: q}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if n := runner.Stats().Runs - before; n != 1 {
		t.Errorf("%d walks", n)
	}
	var vec []gufi.WalkRow
	for _, r := range rows {
		if r.Kind == "vector" {
			vec = append(vec, r)
		}
	}
	sort.SliceStable(vec, func(i, j int) bool { return vec[i].R < vec[j].R })
	var paths []string
	for _, r := range vec {
		paths = append(paths, r.Path)
	}
	if len(paths) == 0 || paths[0] != "x/near.md" || paths[len(paths)-1] != "x/far.md" {
		t.Errorf("by meaning %q", paths)
	}
	slices.Sort(paths)
	if len(slices.Compact(paths)) != len(vec) {
		t.Errorf("a file found twice by meaning: %+v", vec)
	}

	other, err := e.WalkSearch(t.Context(), "near", lim, []string{root}, []gufi.QueryVector{{Pattern: "some-other-model", Hex: q}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := rowsOf(other, "name"); !slices.Equal(got, []string{"x/near.md"}) {
		t.Errorf("names beside another model's vector: %q", got)
	}
	if got := rowsOf(other, "vector"); len(got) != 0 {
		t.Errorf("another model's vector compared: %q", got)
	}
}
