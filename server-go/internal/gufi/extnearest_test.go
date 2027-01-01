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

// angleHex is a unit vector of n floats a radians from floatsHex's, zeros
// after the first two.
func angleHex(n int, a float64) string {
	b := make([]byte, 4*n)
	binary.LittleEndian.PutUint32(b, math.Float32bits(float32(math.Cos(a))))
	binary.LittleEndian.PutUint32(b[4:], math.Float32bits(float32(math.Sin(a))))
	return hex.EncodeToString(b)
}

// vec0 finds the nearest passages of ext_vectors in one pass over its
// chunks. Reading each row's vector through the table, and each row's file
// by a scan of the folder's entries, took 84 s in a folder of 6,090 files
// with 15,956 passages, where vec0's search takes a fifth of a second.
func TestExternalVectorsAreFoundByVec0(t *testing.T) {
	ext := `\.db$`
	lim := WalkLimits{Vectors: 10, VectorsPerDir: 3, External: &ext, CommonOnly: true}
	vecs := []QueryVector{{Pattern: "%all-MiniLM-L6-v2", Hex: floatsHex(384)}, {Pattern: "endpoint-model", Hex: floatsHex(1024), K: 7}}
	copies := externalCopies(t, OnePassStages("budget", lim, []string{"/ix"}, vecs, nil), ext)
	if len(copies) != 4 {
		t.Fatalf("want vec0's search and the plain one for each model, got %d: %q", len(copies), copies)
	}
	for i, k := range map[int]string{0: "x.k = 3 ", 2: "x.k = 7 "} {
		for _, want := range []string{"x.embedding MATCH ", k} {
			if !strings.Contains(copies[i], want) {
				t.Errorf("statement %d lacks %q: %s", i, want, copies[i])
			}
		}
		// Whether a row counts is asked of those found, not of every row.
		if strings.Contains(copies[i], "x.rowid IN (SELECT ") {
			t.Errorf("statement %d asks it of every row first: %s", i, copies[i])
		}
	}
	for i, k := range map[int]string{1: "count(*) IN (0, 3) ", 3: "count(*) IN (0, 7) "} {
		if !strings.Contains(copies[i], "WHERE (SELECT "+k+"AND NOT coalesce(min(g), 0) FROM kn) AND ") || strings.Contains(copies[i], "MATCH") {
			t.Errorf("statement %d measures every row where vec0's are enough: %s", i, copies[i])
		}
	}
	stages := strings.Join(OnePassStages("budget", lim, []string{"/ix"}, vecs, nil), "\n")
	if n := strings.Count(stages, floatsHex(1024)); n != 1 {
		t.Errorf("the model's query vector is sent %d times, not once", n)
	}
	if !strings.Contains(copies[2], "(SELECT qe FROM qm WHERE k = 'v1')") {
		t.Errorf("statement 2 does not read the model's vector from qm: %s", copies[2])
	}
}

// Rows that do not count take none of the nearest places: the passages of
// a file as it was before its last change, another model's, those at other
// dimensions, and files a name filter leaves out.
func TestExternalNearestCountsOnlyRowsThatMatch(t *testing.T) {
	bin := gufiBin(t)
	root := buildFixture(t, bin, t.TempDir())
	local := NewLocal(bin)
	ctx := context.Background()
	dir := filepath.Join(root, "notes")
	res, err := local.Exec(ctx, Command{Tool: ToolSQLite3, Args: []string{"-d", "x", filepath.Join(dir, "db.db"), "SELECT inode, mtime, name FROM entries WHERE type = 'f' ORDER BY name;"}})
	if err != nil {
		t.Fatal(err)
	}
	files := ParseRows(string(res.Stdout), 3)
	if len(files) < 2 {
		t.Fatalf("the fixture's notes folder has %d files", len(files))
	}
	a, b := files[0], files[1]
	const offline, endpoint = "sentence-transformers/all-MiniLM-L6-v2", "endpoint-model"
	// GUFI's schema is the first; the Studio also reads an index whose
	// table is declared with another distance or size, or is an ordinary one.
	vec0 := func(size int, metric string) string {
		return "CREATE VIRTUAL TABLE ext_vectors USING vec0(inode INTEGER, mtime INTEGER, vector_model_name TEXT, vector_native_dimensions INTEGER, " +
			fmt.Sprintf("+chunk_content TEXT, embedding FLOAT32[%d] distance_metric=%s, chunk_size=8);", size, metric)
	}
	for _, table := range []struct {
		name, create string
		size         int
		vec0         bool
	}{
		{"cosine", vec0(4096, "cosine"), 4096, true},
		{"l2", vec0(4096, "L2"), 4096, true},
		{"short", vec0(1024, "cosine"), 1024, false},
		{"plain", "CREATE TABLE ext_vectors (inode TEXT, mtime INT64, vector_model_name TEXT, vector_native_dimensions INT, chunk_content TEXT, embedding BLOB);", 1024, false},
	} {
		n := 0
		row := func(f []string, mtime, model string, native int, angle float64) string {
			n++
			return fmt.Sprintf("INSERT INTO ext_vectors (inode, mtime, vector_model_name, vector_native_dimensions, chunk_content, embedding) VALUES (%s, %s, %s, %d, %s, X'%s');",
				f[0], mtime, q(model), native, q(fmt.Sprintf("passage %d of %s", n, f[2])), angleHex(table.size, angle))
		}
		sql := []string{table.create}
		// Twenty of each, all nearer the query than any row that counts.
		for i := 0; i < 20; i++ {
			near := 0.001 * float64(i)
			sql = append(sql, row(a, a[1]+"1", offline, 384, near), row(b, b[1], "another-model", 384, near), row(b, b[1], offline, 768, near),
				row(a, a[1]+"1", endpoint, 1024, near))
		}
		sql = append(sql, row(a, a[1], offline, 384, 0.5), row(b, b[1], offline, 384, 0.6), row(b, b[1], endpoint, 1024, 0.7))
		db := filepath.Join(dir, "ext_"+table.name+".db")
		if res, err := local.Exec(ctx, Command{Tool: ToolSQLite3, Args: []string{db}, Stdin: []byte(strings.Join(sql, "\n") + "\n")}); err != nil || res.Stderr != "" || strings.Contains(string(res.Stdout), "Error") {
			t.Fatalf("writing %s: %v %s", db, err, res.Stderr)
		}
		ext := "^ext_" + table.name + `\.db$`
		vecs := []QueryVector{{Pattern: "%all-MiniLM-L6-v2", Hex: floatsHex(384)}, {Pattern: endpoint, Hex: floatsHex(1024), K: 2}}
		run := func(refine *RefineSpec, direct bool) string {
			lim := WalkLimits{Words: 10, WordsPerDir: 10, Vectors: 10, VectorsPerDir: 2, External: &ext, CommonOnly: true, DirectEntries: direct}
			out, err := local.Exec(ctx, Command{Tool: ToolQuery, Args: append(append([]string{"-n", "1", "-d", Delim, "--no-print-sql-on-err"}, OnePassStages("budget", lim, []string{root}, vecs, refine)...), root)})
			if err != nil {
				t.Fatal(err)
			}
			for _, l := range strings.Split(strings.TrimSpace(out.Stderr), "\n") {
				// The trace counts these as expected (gufitrace.SplitStderr).
				other := !table.vec0 && (strings.HasSuffix(l, "no such column: x.k") || strings.Contains(l, `Dimension mismatch for query vector for the "embedding" column`))
				if l != "" && !other && !strings.Contains(l, "no such table: extdb.ext_bm25") {
					t.Errorf("%s: %s", table.name, l)
				}
			}
			got := map[string]string{}
			for _, r := range WalkRows(string(out.Stdout), []string{root}, []string{root}) {
				if IsVectorKind(r.Kind) {
					got[r.Kind+" "+r.Name] = fmt.Sprintf("%.3f", r.R)
				}
			}
			return fmt.Sprint(got)
		}
		// The distance is L2 between unit vectors, 2 sin(angle/2), whatever
		// the table's own metric.
		d := func(angle float64) string { return fmt.Sprintf("%.3f", 2*math.Sin(angle/2)) }
		for _, direct := range []bool{false, true} {
			all := fmt.Sprint(map[string]string{"vector " + a[2]: d(0.5), "vector " + b[2]: d(0.6), "v1 " + b[2]: d(0.7)})
			if got := run(nil, direct); got != all {
				t.Errorf("%s direct=%v:\n got %s\nwant %s", table.name, direct, got, all)
			}
			onlyB := fmt.Sprint(map[string]string{"vector " + b[2]: d(0.6), "v1 " + b[2]: d(0.7)})
			if got := run(&RefineSpec{Name: b[2], Text: "budget", Match: "all"}, direct); got != onlyB {
				t.Errorf("%s direct=%v, refined to %s:\n got %s\nwant %s", table.name, direct, b[2], got, onlyB)
			}
		}
	}
}
