package gufi

import (
	"context"
	"fmt"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// A library that selects an endpoint model has its passages' vectors in
// each folder's studio_vectors, keyed by the model's name and dimensions;
// the walk reads them per configured model, as its own rank.
func TestOnePassStagesReadsStudioVectorsPerModel(t *testing.T) {
	lim := WalkLimits{
		Names: 5, Paths: 5, Words: 5, WordsPerDir: 5,
		Vectors: 10, VectorsPerDir: 10, StudioText: true, StudioVectors: true,
	}
	vecs := []QueryVector{
		{Pattern: "minilm-l6-mean-int8", Hex: "00000000"},
		{Pattern: "BAAI/bge-small-en-v1.5", Hex: strings.Repeat("ab", 8), K: 4},
	}
	all := strings.Join(OnePassStages("hello world", lim, []string{"/ix/kb"}, vecs, nil), " ")
	for _, want := range []string{
		"FROM studio_vectors s JOIN gchunks g ON g.cid = s.cid",
		"s.model = 'BAAI/bge-small-en-v1.5'",
		"s.dims * 4 = 8",
		"LIMIT 4;",
		"'v1'",
	} {
		if !strings.Contains(all, want) {
			t.Errorf("no %q in\n%s", want, all)
		}
	}
	// A shared vector alone leaves the table unread: the offline model's
	// gvec is the only own vector there.
	shared := strings.Join(OnePassStages("hello world", lim, []string{"/ix/kb"}, vecs[:1], nil), " ")
	if strings.Contains(shared, "studio_vectors") {
		t.Errorf("studio_vectors read without a per-model vector:\n%s", shared)
	}
	// A library whose own vectors are not read (ext-only, say) does not
	// read the table either.
	lim.StudioVectors = false
	off := strings.Join(OnePassStages("hello world", lim, []string{"/ix/kb"}, vecs, nil), " ")
	if strings.Contains(off, "studio_vectors") {
		t.Errorf("studio_vectors read with StudioVectors off:\n%s", off)
	}
}

// A guarded walk reads the table only in the folders that have it: the
// statement is paired with a test of the folder's sqlite_master, as gvec's
// is, so a folder from before the pass existed is passed over quietly.
func TestOnePassStagesGuardsStudioVectors(t *testing.T) {
	lim := WalkLimits{
		Names: 0, Paths: 0, Words: 0, WordsPerDir: 0,
		Vectors: 10, VectorsPerDir: 3, StudioVectors: true, Guard: true,
	}
	vecs := []QueryVector{{Pattern: "BAAI/bge-small-en-v1.5", Hex: "aabb", K: 3}}
	all := strings.Join(OnePassStages("hello", lim, []string{"/ix"}, vecs, nil), " ")
	if !strings.Contains(all, "--internal-copy "+HasStudioVectorsSQL) {
		t.Errorf("the table is read unguarded:\n%s", all)
	}
	if !strings.Contains(all, "FROM studio_vectors s") {
		t.Errorf("no studio_vectors statement:\n%s", all)
	}
}

// A deployment whose only query embeddings are endpoint models still walks
// its folders: the per-model vectors alone are reason enough for a walk,
// where before only the offline model's shared vector was.
func TestOnePassStagesEndpointOnlyWalk(t *testing.T) {
	lim := WalkLimits{Vectors: 10, VectorsPerDir: 3, StudioVectors: true}
	vecs := []QueryVector{{Pattern: "BAAI/bge-small-en-v1.5", Hex: "aabb", K: 3}}
	stages := OnePassStages("hello", lim, []string{"/ix"}, vecs, nil)
	if stages == nil {
		t.Fatal("an endpoint-only walk was dropped")
	}
	if all := strings.Join(stages, " "); !strings.Contains(all, "FROM studio_vectors s") {
		t.Errorf("no studio_vectors statement:\n%s", all)
	}
}

// The walk finds a file by an endpoint model's vector in the folder's own
// studio_vectors, at the model's dimensions, on a real GUFI index; and a
// guarded walk passes over folders without the table, as an older index is.
func TestWalkReadsStudioVectors(t *testing.T) {
	bin := gufiBin(t)
	root := buildFixture(t, bin, t.TempDir())
	local := NewLocal(bin)
	ctx := context.Background()
	db := filepath.Join(root, "db.db")
	res, err := local.Exec(ctx, Command{Tool: ToolSQLite3, Args: []string{"-d", "x", db, "SELECT inode, name FROM entries WHERE type = 'f' ORDER BY name LIMIT 1;"}})
	if err != nil {
		t.Fatal(err)
	}
	rows := ParseRows(string(res.Stdout), 2)
	if len(rows) == 0 {
		t.Fatalf("no file in the fixture's top folder: %s", res.Stderr)
	}
	inode, name := rows[0][0], rows[0][1]
	// A unit vector (1, 0, 0) as little-endian float32, the query's too:
	// cosine distance 0, the best this model can rank the file.
	const vec = "0000803f0000000000000000"
	res, err = local.Exec(ctx, Command{Tool: ToolSQLite3, Args: []string{db,
		"CREATE TABLE gchunks (cid INTEGER PRIMARY KEY, tinode TEXT, fname TEXT, seq INTEGER, ctext TEXT, h TEXT);",
		fmt.Sprintf("INSERT INTO gchunks VALUES (1, %s, %s, 0, 'a passage about the observatory', 'h1');", q(inode), q(name)),
		"CREATE TABLE studio_vectors (cid INTEGER NOT NULL, model TEXT NOT NULL, dims INTEGER NOT NULL, v BLOB NOT NULL, PRIMARY KEY (cid, model));",
		fmt.Sprintf("INSERT INTO studio_vectors VALUES (1, 'BAAI/bge-small-en-v1.5', 3, X'%s');", vec),
	}})
	if err != nil || res.Stderr != "" {
		t.Fatalf("writing the folder's tables: %v %s", err, res.Stderr)
	}
	runner := NewRunner(NewLocal(bin), nil, RunnerOptions{Concurrency: 1, Threads: 1})
	vecs := []QueryVector{{Pattern: "BAAI/bge-small-en-v1.5", Hex: vec, K: 3}}
	// --internal-copy (GUFI 0.8.1 and later) is what reads the table only in
	// the folders that have it; an older GUFI fails the statement alone,
	// which the trace counts as expected.
	help, _ := exec.Command(filepath.Join(bin, "gufi_query"), "-h").CombinedOutput()
	guards := []bool{false}
	if strings.Contains(string(help), "--internal-copy") {
		guards = append(guards, true)
	}
	for _, guarded := range guards {
		lim := WalkLimits{Vectors: 10, VectorsPerDir: 3, StudioVectors: true, Guard: guarded}
		stages := OnePassStages("observatory", lim, []string{root}, vecs, nil)
		args := append(append([]string{"-n", "1", "-d", Delim, "--no-print-sql-on-err"}, stages...), root)
		out, err := runner.Run(ctx, Command{Tool: ToolQuery, Args: args})
		if err != nil {
			t.Fatalf("guarded=%v: %v", guarded, err)
		}
		found := false
		for _, r := range WalkRows(string(out.Stdout), []string{root}, []string{root}) {
			if r.Kind == "v1" && strings.HasSuffix(r.Path, "/"+name) {
				found = true
			}
		}
		if !found {
			t.Errorf("guarded=%v: no v1 row for %s:\n%s%s", guarded, name, out.Stdout, out.Stderr)
		}
		if guarded && strings.Contains(out.Stderr, "no such table") {
			t.Errorf("guarded walk met a missing table: %s", out.Stderr)
		}
	}
}
