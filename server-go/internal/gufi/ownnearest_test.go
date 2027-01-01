package gufi

import (
	"context"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"math"
	"path/filepath"
	"strings"
	"testing"
)

// unitAt is a unit vector of n floats at angle a in its first two.
func unitAt(n int, a float64) string {
	b := make([]byte, 4*n)
	binary.LittleEndian.PutUint32(b, math.Float32bits(float32(math.Cos(a))))
	binary.LittleEndian.PutUint32(b[4:], math.Float32bits(float32(math.Sin(a))))
	return hex.EncodeToString(b)
}

// The nearest passages are picked before any is matched to its file.
// Matching every passage by a scan of the folder's entries took 17 s for
// an endpoint model's vectors, and 23 s for a search refined by name, in a
// library whose largest folder has 6,090 files.
func TestOwnVectorsArePickedBeforeTheirFiles(t *testing.T) {
	lim := WalkLimits{Words: 10, WordsPerDir: 10, Vectors: 10, VectorsPerDir: 3, StudioVectors: true}
	vecs := []QueryVector{{Pattern: "minilm-l6-mean-int8", Hex: unitAt(384, 0)}, {Pattern: "endpoint-model", Hex: unitAt(16, 0), K: 7}}
	for _, c := range []struct {
		name   string
		refine *RefineSpec
		want   []string
	}{
		{"any file", nil, []string{"ORDER BY d, s.cid LIMIT 7) k CROSS JOIN gchunks g "}},
		{"refined by name", &RefineSpec{Name: "report", Text: "budget", Match: "all"},
			[]string{"ORDER BY d, s.cid LIMIT 7) k CROSS JOIN gchunks g ", "AND cid IN (SELECT g.cid FROM gchunks g ", "ORDER BY distance LIMIT 3) k CROSS JOIN gchunks g "}},
	} {
		all := strings.Join(OnePassStages("budget", lim, []string{"/ix"}, vecs, c.refine), " ")
		for _, w := range c.want {
			if !strings.Contains(all, w) {
				t.Errorf("%s: no %q in\n%s", c.name, w, all)
			}
		}
	}
}

// Passages that do not count take none of the nearest places: those of a
// file no longer in the folder, of one a name filter leaves out, and
// another model's or another size's vectors.
func TestOwnNearestCountsOnlyPassagesThatMatch(t *testing.T) {
	bin := gufiBin(t)
	root := buildFixture(t, bin, t.TempDir())
	local := NewLocal(bin)
	ctx := context.Background()
	db := filepath.Join(root, "notes", "db.db")
	exec := func(sql ...string) string {
		t.Helper()
		res, err := local.Exec(ctx, Command{Tool: ToolSQLite3, Args: []string{"-d", "x", db}, Stdin: []byte(strings.Join(sql, "\n") + "\n")})
		if err != nil || res.Stderr != "" || strings.Contains(string(res.Stdout), "Error") {
			t.Fatalf("%v %s %.300s", err, res.Stderr, res.Stdout)
		}
		return string(res.Stdout)
	}
	res, err := local.Exec(ctx, Command{Tool: ToolSQLite3, Args: []string{"-d", "x", db, "SELECT inode, name FROM entries WHERE type = 'f' ORDER BY name;"}})
	if err != nil {
		t.Fatal(err)
	}
	files := ParseRows(string(res.Stdout), 2)
	if len(files) < 2 {
		t.Fatalf("the fixture's notes folder has %d files", len(files))
	}
	a, b, gone := files[0], files[1], []string{"1", "gone.txt"}
	const offline, endpoint = "minilm-l6-mean-int8", "endpoint-model"
	sql := []string{
		"CREATE TABLE gchunks (cid INTEGER PRIMARY KEY, tinode TEXT, fname TEXT, seq INTEGER, ctext TEXT, h TEXT);",
		"CREATE VIRTUAL TABLE gvec USING vec0(cid INTEGER PRIMARY KEY, fp384 float[384], chunk_size=8);",
		"CREATE TABLE gvecmodel (model TEXT);", "INSERT INTO gvecmodel VALUES (" + q(offline) + ");",
		"CREATE TABLE studio_vectors (cid INTEGER NOT NULL, model TEXT NOT NULL, part INTEGER NOT NULL, dims INTEGER NOT NULL, v BLOB NOT NULL, PRIMARY KEY (cid, model, part));",
	}
	cid := 0
	passage := func(f []string, own, end float64) {
		cid++
		sql = append(sql, fmt.Sprintf("INSERT INTO gchunks VALUES (%d, %s, %s, 0, 'passage %d', 'h');", cid, q(f[0]), q(f[1]), cid),
			fmt.Sprintf("INSERT INTO gvec (cid, fp384) VALUES (%d, X'%s');", cid, unitAt(384, own)),
			fmt.Sprintf("INSERT INTO studio_vectors VALUES (%d, %s, 0, 16, X'%s');", cid, q(endpoint), unitAt(16, end)),
			fmt.Sprintf("INSERT INTO studio_vectors VALUES (%d, 'another-model', 0, 16, X'%s');", cid, unitAt(16, 0)),
			fmt.Sprintf("INSERT INTO studio_vectors VALUES (%d, %s, 1, 8, X'%s');", cid, q(endpoint), unitAt(8, 0)))
	}
	// Twenty passages of the first file, then of one that is gone, nearer
	// than any of the second file's.
	for i := 0; i < 20; i++ {
		passage(a, 0.3+0.001*float64(i), 0.3+0.001*float64(i))
		passage(gone, 1.5, 0.001*float64(i))
	}
	passage(b, 0.6, 0.7)
	exec(sql...)
	d := func(angle float64) string { return fmt.Sprintf("%.3f", 2*math.Sin(angle/2)) }
	run := func(vecs []QueryVector, refine *RefineSpec, direct bool) (string, string) {
		lim := WalkLimits{Words: 10, WordsPerDir: 10, Vectors: 10, VectorsPerDir: 2, StudioVectors: true, DirectEntries: direct}
		out, err := local.Exec(ctx, Command{Tool: ToolQuery, Args: append(append([]string{"-n", "1", "-d", Delim, "--no-print-sql-on-err", "--max-level", "0"}, OnePassStages("budget", lim, []string{filepath.Join(root, "notes")}, vecs, refine)...), filepath.Join(root, "notes"))})
		if err != nil {
			t.Fatal(err)
		}
		got := map[string]string{}
		for _, r := range WalkRows(string(out.Stdout), []string{filepath.Join(root, "notes")}, []string{root}) {
			if IsVectorKind(r.Kind) {
				got[r.Kind+" "+r.Name] = fmt.Sprintf("%.3f", r.R)
			}
		}
		return fmt.Sprint(got), out.Stderr
	}
	vecs := []QueryVector{{Pattern: offline, Hex: unitAt(384, 0)}, {Pattern: endpoint, Hex: unitAt(16, 0), K: 2}}
	onlyB := &RefineSpec{Name: b[1], Text: "budget", Match: "all"}
	for _, direct := range []bool{false, true} {
		for _, c := range []struct {
			name   string
			vecs   []QueryVector
			refine *RefineSpec
			want   map[string]string
		}{
			{"any file", vecs, nil, map[string]string{"vector " + a[1]: d(0.3), "v1 " + a[1]: d(0.3)}},
			{"refined to " + b[1], vecs, onlyB, map[string]string{"vector " + b[1]: d(0.6), "v1 " + b[1]: d(0.7)}},
			// The folder's own model has no query vector here: nothing from
			// gvec, with no error to stop what follows it.
			{"no vector for the folder's model", []QueryVector{{Pattern: "other-offline", Hex: unitAt(384, 0)}, vecs[1]}, onlyB, map[string]string{"v1 " + b[1]: d(0.7)}},
		} {
			got, stderr := run(c.vecs, c.refine, direct)
			if want := fmt.Sprint(c.want); got != want {
				t.Errorf("%s, direct=%v:\n got %s\nwant %s\n%s", c.name, direct, got, want, stderr)
			}
			if c.refine != nil && strings.TrimSpace(stderr) != "" {
				t.Errorf("%s, direct=%v: %s", c.name, direct, stderr)
			}
		}
	}
}
