package search

import (
	"context"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/embed"
	"github.com/parallelworks/activate-studio/server-go/internal/gufi"
	"github.com/parallelworks/activate-studio/server-go/internal/gufitrace"
	"github.com/parallelworks/activate-studio/server-go/internal/libraries"
)

// madeUpVector is a unit vector of dims floats, the same each time.
func madeUpVector(dims int) []float64 {
	v := make([]float64, dims)
	var n float64
	for i := range v {
		v[i] = math.Sin(float64(i)*0.37 + 0.1)
		n += v[i] * v[i]
	}
	for i := range v {
		v[i] /= math.Sqrt(n)
	}
	return v
}

// endpointOf answers /v1/embeddings with madeUpVector(dims) for every
// input.
func endpointOf(t *testing.T, dims int) *embed.OpenAI {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Input []string `json:"input"`
		}
		json.NewDecoder(r.Body).Decode(&req)
		var data []map[string]any
		for i := range req.Input {
			data = append(data, map[string]any{"index": i, "embedding": madeUpVector(dims)})
		}
		json.NewEncoder(w).Encode(map[string]any{"data": data, "usage": map[string]int{"prompt_tokens": 1, "total_tokens": 1}})
	}))
	t.Cleanup(srv.Close)
	return &embed.OpenAI{BaseURL: srv.URL + "/v1", Client: srv.Client(), Retries: -1}
}

// endpointModel is the made-up endpoint model's name.
const endpointModel = "text-embedding-made-up"

// lineEngine is an engine over a main library of n files in ten folders,
// indexed by the GUFI in STUDIO_GUFI_BIN (default /opt/gufi/bin) with
// forward slashes, as the Studio hands a GUFI built under Cygwin its paths.
// With dims above 0, the endpoint model searches with madeUpVector(dims),
// and f00007.txt has one passage, in the folder's words too, whose vector
// is that one, so the search by meaning finds it first.
func lineEngine(t *testing.T, n, dims int) *Engine {
	t.Helper()
	bin := os.Getenv("STUDIO_GUFI_BIN")
	if bin == "" {
		bin = realGufi
	}
	if _, err := exec.LookPath(filepath.Join(bin, "gufi_dir2index")); err != nil {
		t.Skip("GUFI not installed")
	}
	dir := t.TempDir()
	kb, ix := filepath.Join(dir, "kb"), filepath.Join(dir, "ix")
	for i := range n {
		write(t, filepath.Join(kb, fmt.Sprintf("d%d", i%10), fmt.Sprintf("f%05d.txt", i)), i+1)
	}
	os.MkdirAll(filepath.Join(ix, "gufi"), 0o755)
	if out, err := exec.Command(filepath.Join(bin, "gufi_dir2index"), "-x", filepath.ToSlash(kb), filepath.ToSlash(filepath.Join(ix, "gufi"))).CombinedOutput(); err != nil {
		t.Fatalf("%s %v", out, err)
	}
	gufiIndex := filepath.Join(ix, "gufi", "kb")
	if dims > 0 {
		b := make([]byte, 4*dims)
		for i, x := range madeUpVector(dims) {
			binary.LittleEndian.PutUint32(b[4*i:], math.Float32bits(float32(x)))
		}
		sql := "CREATE VIRTUAL TABLE words USING fts5(tinode UNINDEXED, fname UNINDEXED, wordf); " +
			"INSERT INTO words SELECT inode, name, 'A passage about the heron colony.' FROM entries WHERE name = 'f00007.txt'; " +
			"CREATE TABLE gchunks (cid INTEGER PRIMARY KEY, tinode TEXT, fname TEXT, seq INTEGER, ctext TEXT, h TEXT); " +
			"CREATE TABLE studio_vectors (cid INTEGER NOT NULL, model TEXT NOT NULL, part INTEGER NOT NULL, dims INTEGER NOT NULL, v BLOB NOT NULL, PRIMARY KEY (cid, model, part)); " +
			"INSERT INTO gchunks (tinode, fname, seq, ctext, h) SELECT inode, name, 0, 'A passage about the heron colony.', '' FROM entries WHERE name = 'f00007.txt'; " +
			fmt.Sprintf("INSERT INTO studio_vectors VALUES ((SELECT max(cid) FROM gchunks), '%s', 0, %d, X'%s');", endpointModel, dims, hex.EncodeToString(b))
		cmd := exec.Command(filepath.Join(bin, "gufi_sqlite3"), filepath.Join(gufiIndex, "d7", "db.db"))
		cmd.Stdin = strings.NewReader(sql + "\n")
		if out, err := cmd.CombinedOutput(); err != nil || strings.Contains(string(out), "Error") {
			t.Fatalf("%v %s", err, out)
		}
	}
	local := gufi.NewRunner(gufi.NewLocal(bin), nil, gufi.RunnerOptions{Threads: 4})
	getenv := func(string) string { return "" }
	reg := libraries.New(libraries.Options{KBRoot: kb, IndexBase: ix, GufiIndex: gufiIndex, GufiBin: bin, Getenv: getenv, Runner: local})
	reg.Probe(context.Background(), gufiIndex)
	t.Cleanup(reg.CountedForTests)
	e := &Engine{Reg: reg, GufiBin: bin, GufiIndex: gufiIndex, KBRoot: kb, IndexBase: ix, Getenv: getenv, Local: local,
		Log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	if dims > 0 {
		e.QueryModels = []QueryModel{{Name: endpointModel, Client: endpointOf(t, dims)}}
	}
	return e
}

// lineSearch searches the main library for q, by meaning too, and gives
// the hits, what was left out and the walk's command as the trace has it.
func lineSearch(t *testing.T, e *Engine, q string) ([]ScopedHit, []libraries.Omission, string) {
	t.Helper()
	libs, _, err := e.Reg.Scope(context.Background(), nil, libraries.ViewerOf(""), "kb")
	if err != nil {
		t.Fatal(err)
	}
	om := &libraries.Omissions{}
	ctx, cmds := gufitrace.Start(context.Background(), "test")
	hits := e.SearchScope(ctx, libs, q, 10, ScopeOpts{Semantic: true, Omitted: om, DeadlineMs: -1})
	walk := ""
	for _, c := range cmds() {
		if strings.Contains(c.Command, " -E ") {
			walk = c.Command
			exit := "none"
			if c.Exit != nil {
				exit = fmt.Sprint(*c.Exit)
			}
			t.Logf("%q: the walk, %d characters as the trace quotes it, its query vectors in a file: %v; exit %s %s", q, len(c.Command), strings.Contains(c.Command, " AS "+gufi.VectorsDB), exit, c.Failed)
		}
	}
	return hits, om.Items(), walk
}

// foundBy is the kinds f00007.txt was found by, "" where it was not.
func foundBy(hits []ScopedHit) string {
	for _, h := range hits {
		if strings.HasSuffix(h.Path, "f00007.txt") {
			return "found " + strings.Join(h.Kinds, " ")
		}
	}
	return ""
}

// A search of a library on this computer with an endpoint model beside it
// runs whole, whatever the model's dimensions: a file is found by name
// and by meaning, and nothing is left out, as without the model. Windows
// starts gufi_query with a command line of at most 32,767 characters,
// and each argument whole only up to about 8 KB to GUFI built under
// Cygwin, which a walk with a large model's vector can pass: there it
// reads its query vectors from a file.
func TestASearchWithAnEndpointModelRunsWhole(t *testing.T) {
	for _, dims := range []int{0, 384, 1536, 3072} {
		t.Run(fmt.Sprintf("%d dimensions", dims), func(t *testing.T) {
			e := lineEngine(t, 30, dims)
			queries := []string{"f00007"}
			if dims > 0 {
				queries = append(queries, "heron colony")
			}
			for _, q := range queries {
				hits, left, _ := lineSearch(t, e, q)
				for _, o := range left {
					t.Errorf("%q left out: %s: %s", q, o.Label, o.Reason)
				}
				by := foundBy(hits)
				if q == "f00007" && by == "" {
					t.Errorf("f00007.txt not found by name: %d hits", len(hits))
				}
				if q != "f00007" && !strings.Contains(by, "vector") {
					t.Errorf("f00007.txt not found by meaning: %q", by)
				}
			}
		})
	}
}

// Where a walk here is longer than this computer starts a program with,
// in all or in one argument, its query vectors are read from a file of
// the walk's own: the hits are the same, no vector is in the command, its
// words still are, and the file is gone when the walk ends. Linux has no
// such limits, so the test gives it one at a time.
func TestAWalkTooLongReadsItsVectorsFromAFile(t *testing.T) {
	long := regexp.MustCompile(`[0-9A-Fa-f]{200,}`)
	for _, limit := range []string{"the command line", "one argument"} {
		t.Run(limit, func(t *testing.T) {
			e := lineEngine(t, 30, 1536)
			dir := t.TempDir()
			walkValuesDirFor = func(string) string { return filepath.Join(dir, "walk") }
			t.Cleanup(func() { walkValuesDirFor = walkValuesDir })
			before, _, walk0 := lineSearch(t, e, "heron colony")
			if by := foundBy(before); !strings.Contains(by, "vector") || !long.MatchString(walk0) {
				t.Fatalf("f00007.txt not found by meaning without a limit, or no vector in the walk: %q", by)
			}
			wasLine, wasArg := commandLineMax, argMax
			t.Cleanup(func() { commandLineMax, argMax = wasLine, wasArg })
			if limit == "the command line" {
				commandLineMax = 20000
			} else {
				argMax = 8000
			}
			after, left, walk := lineSearch(t, e, "heron colony")
			for _, o := range left {
				t.Errorf("left out: %s: %s", o.Label, o.Reason)
			}
			b0, _ := json.Marshal(before)
			b1, _ := json.Marshal(after)
			if string(b0) != string(b1) {
				t.Errorf("other hits with the vectors in a file:\n%s\nwant\n%s", b1, b0)
			}
			if !strings.Contains(walk, " AS "+gufi.VectorsDB) || long.MatchString(walk) || !strings.Contains(walk, "heron") {
				t.Errorf("the walk's vectors are in its command, or its words are not: %.300s", walk)
			}
			if ents, _ := os.ReadDir(filepath.Join(dir, "walk")); len(ents) != 0 {
				t.Errorf("%d files left after the walk", len(ents))
			}
			if st, err := os.Stat(filepath.Join(dir, "walk")); err != nil || (runtime.GOOS != "windows" && st.Mode().Perm() != 0o700) {
				t.Errorf("the folder: %v %v", st, err)
			}
		})
	}
}

// A walk without an endpoint model is never changed here: its arguments
// are within both limits on Windows, and elsewhere there are none.
func TestAWalkWithoutAnEndpointModelIsUnchanged(t *testing.T) {
	e := lineEngine(t, 30, 0)
	dir := t.TempDir()
	walkValuesDirFor = func(string) string { return filepath.Join(dir, "walk") }
	t.Cleanup(func() { walkValuesDirFor = walkValuesDir })
	_, _, before := lineSearch(t, e, "f00007")
	wasLine, wasArg := commandLineMax, argMax
	t.Cleanup(func() { commandLineMax, argMax = wasLine, wasArg })
	commandLineMax, argMax = 32767, 8000
	_, _, after := lineSearch(t, e, "f00007")
	if before == "" || before != after {
		t.Errorf("the walk changed:\n%.300s\nwas\n%.300s", after, before)
	}
	if _, err := os.Stat(filepath.Join(dir, "walk")); err == nil {
		t.Errorf("a vectors folder was made")
	}
}

// Where that file cannot be written, the walk runs with names and words
// and says that meaning was left out; it never fails whole.
func TestAWalkWhoseValuesCannotBeWrittenRunsWithNamesAndWords(t *testing.T) {
	e := lineEngine(t, 30, 1536)
	notDir := filepath.Join(t.TempDir(), "a-file")
	os.WriteFile(notDir, nil, 0o600)
	walkValuesDirFor = func(string) string { return filepath.Join(notDir, "walk") }
	t.Cleanup(func() { walkValuesDirFor = walkValuesDir })
	was := commandLineMax
	commandLineMax = 20000
	t.Cleanup(func() { commandLineMax = was })
	for _, q := range []string{"f00007", "heron colony"} {
		hits, left, walk := lineSearch(t, e, q)
		if len(left) != 1 || !left[0].Partial || !strings.Contains(left[0].Reason, "meaning was left out, as the file its query vectors are read from could not be written") {
			t.Errorf("%q: left out %+v", q, left)
		}
		if walk == "" || strings.Contains(walk, endpointModel) {
			t.Errorf("%q: the walk ran by meaning, or not at all", q)
		}
		by := foundBy(hits)
		if q == "f00007" && by == "" {
			t.Errorf("f00007.txt not found by name: %d hits", len(hits))
		}
		if strings.Contains(by, "vector") {
			t.Errorf("%q: found by meaning: %q", q, by)
		}
	}
}

// At start the files a stopped walk left are removed, and nothing else.
func TestSweepWalkValuesRemovesWhatAStopLeft(t *testing.T) {
	base := filepath.Join(t.TempDir(), "ix")
	dir := walkValuesDir(base)
	t.Cleanup(func() { os.RemoveAll(dir) })
	os.MkdirAll(dir, 0o700)
	os.WriteFile(filepath.Join(dir, walkValuesPrefix+"123.db"), []byte("x"), 0o600)
	os.WriteFile(filepath.Join(dir, "other"), []byte("x"), 0o600)
	SweepWalkValues(base)
	var left []string
	ents, _ := os.ReadDir(dir)
	for _, e := range ents {
		left = append(left, e.Name())
	}
	if strings.Join(left, " ") != "other" {
		t.Errorf("left: %v", left)
	}
	if walkValuesDir(base) == walkValuesDir(base+"2") || filepath.Dir(dir) != filepath.Clean(os.TempDir()) {
		t.Errorf("the folder %s", dir)
	}
}

// Only Windows limits a walk's command line and its arguments; elsewhere
// nothing changes.
func TestOnlyWindowsLimitsTheCommandLine(t *testing.T) {
	if want := map[bool]int{true: 32767, false: 0}[runtime.GOOS == "windows"]; commandLineMax != want {
		t.Errorf("commandLineMax %d on %s", commandLineMax, runtime.GOOS)
	}
	if want := map[bool]int{true: 8000, false: 0}[runtime.GOOS == "windows"]; argMax != want {
		t.Errorf("argMax %d on %s", argMax, runtime.GOOS)
	}
	if got, want := windowsLineLen([]string{`C:\Program Files\gufi_query`, "a b", `x"y`, ""}), len(`"C:\Program Files\gufi_query" "a b" x\"y ""`); got != want {
		t.Errorf("windowsLineLen %d, want %d", got, want)
	}
}
