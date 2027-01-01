package extdb

import (
	"context"
	"database/sql"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/embed"
	"github.com/parallelworks/activate-studio/server-go/internal/gufi"
	"github.com/parallelworks/activate-studio/server-go/internal/maps"
	"github.com/parallelworks/activate-studio/server-go/internal/sqliteuri"
)

// convertBin is a GUFI bin folder with gufi_dir2index, gufi_query (with
// --external-copy) and a gufi_sqlite3 with sqlite-vec and fts5
// (STUDIO_GUFI_BIN, default /opt/gufi/bin), or the test is skipped.
func convertBin(t *testing.T) string {
	t.Helper()
	bin := filepath.Dir(vecSqlite3(t))
	for _, tool := range []string{"gufi_dir2index", "gufi_query"} {
		if !executable(filepath.Join(bin, tool)) {
			t.Skipf("no %s in %s", tool, bin)
		}
	}
	if out, _ := exec.Command(filepath.Join(bin, "gufi_query"), "-h").CombinedOutput(); !strings.Contains(string(out), "--external-copy") {
		t.Skipf("gufi_query in %s has no --external-copy", bin)
	}
	return bin
}

// vecOf is a unit 384-float vector with a one in dimension d, as bytes.
func vecOf(d int) []byte {
	b := make([]byte, 384*4)
	binary.LittleEndian.PutUint32(b[d*4:], math.Float32bits(1))
	return b
}

// studioTree is an index of a folder made by gufi_dir2index, with the
// Studio's text and vector tables in each db.db as a build there leaves
// them: words for every file, and passages with vectors for those vecs
// names (a vector's one dimension by file name).
func studioTree(t *testing.T, bin string, files map[string]string, modes map[string]os.FileMode, vecs map[string]int) (src, tree string) {
	t.Helper()
	bytes := map[string][]byte{}
	for name, d := range vecs {
		bytes[name] = vecOf(d)
	}
	return studioTreeVecs(t, bin, files, modes, bytes)
}

// studioTreeVecs is studioTree with each file's 384-float vector given.
func studioTreeVecs(t *testing.T, bin string, files map[string]string, modes map[string]os.FileMode, vecs map[string][]byte) (src, tree string) {
	t.Helper()
	top := t.TempDir()
	src = filepath.Join(top, "papers")
	for name, text := range files {
		p := filepath.Join(src, name)
		os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
		if m, ok := modes[name]; ok {
			os.Chmod(p, m)
		}
	}
	idx := filepath.Join(top, "idx")
	if out, err := exec.Command(filepath.Join(bin, "gufi_dir2index"), "-n", "2", "-x", src, idx).CombinedOutput(); err != nil {
		t.Fatalf("gufi_dir2index: %v %s", err, out)
	}
	tree = filepath.Join(idx, "papers")
	var cases []string
	for name, text := range files {
		cases = append(cases, fmt.Sprintf("WHEN %s THEN %s", quote(filepath.Base(name)), quote(text)))
	}
	sort.Strings(cases)
	var vcases []string
	for name, v := range vecs {
		vcases = append(vcases, fmt.Sprintf("WHEN %s THEN X'%s'", quote(filepath.Base(name)), hex.EncodeToString(v)))
	}
	sort.Strings(vcases)
	filepath.Walk(tree, func(p string, info os.FileInfo, err error) error {
		if err != nil || info.Name() != "db.db" {
			return nil
		}
		stmts := []string{
			"CREATE VIRTUAL TABLE words USING fts5(tinode UNINDEXED, fname UNINDEXED, wordf);",
			"INSERT INTO words SELECT inode, name, CASE name " + strings.Join(cases, " ") + " END FROM entries WHERE type = 'f';",
			"CREATE TABLE gchunks (cid INTEGER PRIMARY KEY, tinode TEXT, fname TEXT, seq INTEGER, ctext TEXT, h TEXT);",
			"CREATE VIRTUAL TABLE gvec USING vec0(cid INTEGER PRIMARY KEY, fp384 float[384]);",
			"CREATE TABLE gvecmodel (model TEXT); INSERT INTO gvecmodel VALUES ('minilm384');",
		}
		if len(vcases) > 0 {
			stmts = append(stmts,
				"INSERT INTO gchunks (tinode, fname, seq, ctext, h) SELECT inode, name, 0, CASE name "+strings.Join(cases, " ")+" END, name FROM entries WHERE type = 'f' AND (CASE name "+strings.Join(vcases, " ")+" END) IS NOT NULL;",
				"INSERT INTO gvec (cid, fp384) SELECT g.cid, CASE g.fname "+strings.Join(vcases, " ")+" END FROM gchunks g;")
		}
		if out, err := exec.Command(filepath.Join(bin, "gufi_sqlite3"), p, strings.Join(stmts, "\n")).CombinedOutput(); err != nil || strings.Contains(string(out), "Error") {
			t.Fatalf("%s: %v %s", p, err, out)
		}
		return nil
	})
	return src, tree
}

// tablesOf is a db.db's tables of the Studio's own.
func tablesOf(t *testing.T, db string) []string {
	t.Helper()
	got, err := ownTables(db)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for n := range got {
		out = append(out, n)
	}
	sort.Strings(out)
	return out
}

// walk runs the Studio's search walk on a tree, as it runs on a remote
// library's host, and gives its rows of a kind as "name:snippet".
func walk(t *testing.T, bin, tree, query string, lim gufi.WalkLimits, vecs []gufi.QueryVector, kind string) []string {
	t.Helper()
	stages := gufi.OnePassStages(query, lim, []string{tree}, vecs, nil)
	args := append([]string{"-n", "2", "-d", "\x1e", "-a", "1", "--no-print-sql-on-err"}, stages...)
	out, err := exec.Command(filepath.Join(bin, "gufi_query"), append(args, tree)...).Output()
	if err != nil {
		t.Fatalf("gufi_query: %v", err)
	}
	var got []string
	for _, r := range gufi.WalkRows(string(out), []string{tree}, []string{tree}) {
		if r.Kind == kind {
			got = append(got, filepath.Base(r.Path)+":"+r.Snippet)
		}
	}
	return got
}

func searchLimits() gufi.WalkLimits {
	ext := `\.db$`
	return gufi.WalkLimits{Names: 5, Paths: 5, Words: 30, WordsPerDir: 10, Vectors: 10, VectorsPerDir: 3, External: &ext}
}

// A library's index written in the Studio's tables moves into GUFI's
// common schema in place: its shards beside each db.db, classed and moded
// as the Studio writes them here, its spread tree, artifact and record in
// the library's folder, and no Studio table left in any db.db. Search by
// words and by meaning then finds each file once, from the shards alone;
// a second conversion changes nothing.
func TestConvertTree(t *testing.T) {
	bin := convertBin(t)
	files := map[string]string{
		"heron.txt":       "the heron colony nests by the river",
		"kestrel.txt":     "kestrel survey of the moor",
		"sub/budget.txt":  "budget for the observatory",
		"sub/private.txt": "a note nobody else reads",
	}
	src, tree := studioTree(t, bin, files, map[string]os.FileMode{"kestrel.txt": 0o640, "sub/budget.txt": 0o600, "sub/private.txt": 0o200},
		map[string]int{"heron.txt": 3, "sub/budget.txt": 7})
	lib := filepath.Join(t.TempDir(), ".extdb")
	rep, err := ConvertTree(context.Background(), tree, ConvertOptions{Dir: lib, Source: src, GufiBin: bin, Vectors: true})
	if err != nil {
		t.Fatalf("%v (%+v)", err, rep)
	}
	if rep.Format != Prefix || rep.Files != 4 || rep.Shards != 3 || rep.Vectors != 2 || rep.Chunks != 2 || rep.Dropped != 2 || rep.Error != "" || rep.VectorsKept {
		t.Fatalf("report %+v", rep)
	}
	if rep.Fsid != Fsid(src) {
		t.Errorf("fsid %q, want %q", rep.Fsid, Fsid(src))
	}
	for _, d := range []string{tree, filepath.Join(tree, "sub")} {
		if got := tablesOf(t, filepath.Join(d, "db.db")); len(got) != 0 {
			t.Errorf("%s keeps %v", d, got)
		}
	}
	uid, gid := os.Getuid(), os.Getgid()
	modes := map[string]os.FileMode{}
	for _, d := range []string{tree, filepath.Join(tree, "sub")} {
		for _, s := range shardsIn(t, d) {
			st, _ := os.Stat(filepath.Join(d, s))
			modes[strings.TrimPrefix(filepath.Join(d, s), tree+"/")] = st.Mode().Perm()
		}
	}
	// Files of the folder's owner that the owner may read are ext_ur.db
	// whatever else may read them (GUFI's order); one the owner may not
	// read is in a shard of its owner and group, with its mode and the
	// owner's read and write. Shards of other owners' files are made only
	// by root (TestSpreadAndShards, and the bed).
	want := map[string]os.FileMode{"ext_ur.db": 0o600, "sub/ext_ur.db": 0o600, fmt.Sprintf("sub/ext_%d_%d.db", uid, gid): 0o600}
	if fmt.Sprint(modes) != fmt.Sprint(want) {
		t.Errorf("shards %v, want %v", modes, want)
	}
	rec := ReadRecord(lib)
	if rec.Format != Prefix || rec.Fsid != rep.Fsid || rec.Files != 4 || rec.Chunks != 2 {
		t.Errorf("record %+v", rec)
	}
	for _, p := range []string{filepath.Join(lib, ArtifactFile), filepath.Join(lib, "spread", Prefix, FsidFolder(rep.Fsid)), filepath.Join(lib, "spread", "ext.sql")} {
		if _, err := os.Stat(p); err != nil {
			t.Errorf("no %s", p)
		}
	}

	// Words: the Studio's own words table is gone, so the walk reads the
	// shards alone; each file is one row.
	lim := searchLimits()
	if got := walk(t, bin, tree, "kestrel", lim, nil, "fts"); len(got) != 1 || !strings.HasPrefix(got[0], "kestrel.txt:") {
		t.Errorf("words: %v", got)
	}
	if got := walk(t, bin, tree, "observatory", lim, nil, "fts"); len(got) != 1 || !strings.HasPrefix(got[0], "budget.txt:") {
		t.Errorf("words below: %v", got)
	}
	// Meaning: a query near the heron's vector finds it first, with its
	// passage, once.
	q := []gufi.QueryVector{{Pattern: "%all-MiniLM-L6-v2", Hex: strings.ToUpper(hex.EncodeToString(vecOf(3)))}}
	got := walk(t, bin, tree, "nothing-by-name", lim, q, "vector")
	if len(got) != 2 || got[0] != "heron.txt:the heron colony nests by the river" || !strings.HasPrefix(got[1], "budget.txt:") {
		t.Errorf("meaning: %v", got)
	}

	// Again: nothing to drop, the same shards and record.
	again, err := ConvertTree(context.Background(), tree, ConvertOptions{Dir: lib, Source: "/elsewhere", GufiBin: bin, Vectors: true})
	if err != nil || again.Format != Prefix || again.Dropped != 0 || again.Files != 4 || again.Fsid != rep.Fsid {
		t.Errorf("again: %+v %v", again, err)
	}
}

// vec2 is a unit 2-float vector, as bytes.
func vec2(a, b float32) []byte {
	buf := make([]byte, 8)
	binary.LittleEndian.PutUint32(buf[0:], math.Float32bits(a))
	binary.LittleEndian.PutUint32(buf[4:], math.Float32bits(b))
	return buf
}

// A library whose embedding model is an endpoint's: the conversion makes
// its vectors with the endpoint and writes them in the shards' ext_vectors
// under the model's name, so a query that model embeds finds the right
// file; a conversion after the model is removed drops them.
func TestConvertTreeEndpointModel(t *testing.T) {
	bin := convertBin(t)
	code := strings.Repeat("x = 1\n", 334) // 2,004 characters
	files := map[string]string{
		"heron.txt":   "the heron colony nests by the river",
		"kestrel.txt": "kestrel survey of the moor",
		"code.py":     code,
	}
	src, tree := studioTree(t, bin, files, nil, nil)
	// The endpoint's "meaning": passages about the heron one way, the rest
	// the other. longest is the longest input it was asked to embed.
	var longest int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Input []string `json:"input"`
		}
		json.NewDecoder(r.Body).Decode(&req)
		data := make([]map[string]any, len(req.Input))
		for i, in := range req.Input {
			if len(in) > longest {
				longest = len(in)
			}
			v := []float64{1, 0}
			if strings.Contains(strings.ToLower(in), "heron") {
				v = []float64{0, 1}
			}
			data[i] = map[string]any{"index": i, "embedding": v}
		}
		json.NewEncoder(w).Encode(map[string]any{"data": data, "usage": map[string]int{"prompt_tokens": len(req.Input), "total_tokens": len(req.Input)}})
	}))
	defer srv.Close()
	const model = "test/bge"
	client := &embed.OpenAI{BaseURL: srv.URL, Model: model, Client: srv.Client()}
	lib := filepath.Join(t.TempDir(), ".extdb")
	rep, err := ConvertTree(context.Background(), tree, ConvertOptions{Dir: lib, Source: src, GufiBin: bin, Vectors: true, Endpoint: client, EmbedModel: model})
	if err != nil {
		t.Fatalf("%v (%+v)", err, rep)
	}
	// The export splits the 2,004-character file into two chunks, and each
	// chunk into the model window's passages: more vectors than chunks.
	if rep.Format != Prefix || rep.EmbedModel != model || rep.Embedded < rep.Chunks || rep.Embedded < 4 {
		t.Fatalf("report %+v", rep)
	}
	// EmbedChars is 0 here, the offline window: each chunk is cut into
	// 800-character passages, and no input is longer.
	if longest != 800 {
		t.Errorf("longest input embedded %d characters, want the 800-character passage", longest)
	}
	if rec := ReadRecord(lib); rec.EmbedModel != model || rec.EmbedEndpoint != srv.URL {
		t.Errorf("record %+v", rec)
	}
	lim := searchLimits()
	q := []gufi.QueryVector{{Pattern: model, Hex: strings.ToUpper(hex.EncodeToString(vec2(0, 1)))}}
	got := walk(t, bin, tree, "nothing-by-name", lim, q, "vector")
	if len(got) == 0 || !strings.HasPrefix(got[0], "heron.txt:") {
		t.Errorf("meaning with the endpoint model: %v", got)
	}
	// The model removed: its vectors go, and a query of it finds nothing.
	rep2, err := ConvertTree(context.Background(), tree, ConvertOptions{Dir: lib, Source: src, GufiBin: bin, Vectors: true})
	if err != nil || rep2.EmbedModel != "" {
		t.Fatalf("removed: %+v %v", rep2, err)
	}
	if rec := ReadRecord(lib); rec.EmbedModel != "" || rec.EmbedEndpoint != "" {
		t.Errorf("record after removal %+v", rec)
	}
	if got := walk(t, bin, tree, "nothing-by-name", lim, q, "vector"); len(got) != 0 {
		t.Errorf("meaning after removal: %v", got)
	}
}

// A model name that stays while the endpoint changes answers different
// vectors: the library is embedded again in place, and the search with the
// new endpoint's query vector finds the text.
func TestSameModelAtAnotherEndpointReembeds(t *testing.T) {
	bin := convertBin(t)
	src, tree := studioTree(t, bin, map[string]string{
		"heron.txt":   "the heron colony nests by the river",
		"kestrel.txt": "kestrel survey of the moor",
	}, nil, nil)
	first := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Input []string `json:"input"`
		}
		json.NewDecoder(r.Body).Decode(&req)
		data := make([]map[string]any, len(req.Input))
		for i := range req.Input {
			data[i] = map[string]any{"index": i, "embedding": []float64{0, 1}}
		}
		json.NewEncoder(w).Encode(map[string]any{"data": data})
	}))
	defer first.Close()
	second := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Input []string `json:"input"`
		}
		json.NewDecoder(r.Body).Decode(&req)
		data := make([]map[string]any, len(req.Input))
		for i, in := range req.Input {
			v := []float64{0, 1}
			if strings.Contains(strings.ToLower(in), "heron") {
				v = []float64{1, 0}
			}
			data[i] = map[string]any{"index": i, "embedding": v}
		}
		json.NewEncoder(w).Encode(map[string]any{"data": data})
	}))
	defer second.Close()
	const model = "test/bge"
	lib := filepath.Join(t.TempDir(), ".extdb")
	opts := ConvertOptions{Dir: lib, Source: src, GufiBin: bin, Vectors: true,
		Endpoint: &embed.OpenAI{BaseURL: first.URL, Model: model, Client: first.Client()}, EmbedModel: model}
	if _, err := ConvertTree(context.Background(), tree, opts); err != nil {
		t.Fatal(err)
	}
	opts.Endpoint = &embed.OpenAI{BaseURL: second.URL, Model: model, Client: second.Client()}
	rep, err := ConvertTree(context.Background(), tree, opts)
	if err != nil {
		t.Fatal(err)
	}
	if rep.Embedded == 0 || rep.Chunks == 0 {
		t.Errorf("the same model at another endpoint embedded nothing: %+v", rep)
	}
	if rec := ReadRecord(lib); rec.EmbedModel != model || rec.EmbedEndpoint != second.URL {
		t.Errorf("record after the endpoint change %+v, want %s at %s", rec, model, second.URL)
	}
	lim := searchLimits()
	q := []gufi.QueryVector{{Pattern: model, Hex: strings.ToUpper(hex.EncodeToString(vec2(1, 0)))}}
	got := walk(t, bin, tree, "nothing-by-name", lim, q, "vector")
	if len(got) == 0 || !strings.HasPrefix(got[0], "heron.txt:") {
		t.Errorf("the new endpoint's vectors: %v", got)
	}
}

// A switch to a model whose endpoint fails keeps the old model's vectors:
// the record still names them, and a search with the old model's query
// vector still finds the passage.
func TestFailedSwitchKeepsOldVectors(t *testing.T) {
	bin := convertBin(t)
	src, tree := studioTree(t, bin, map[string]string{"heron.txt": "the heron colony nests by the river"}, nil, nil)
	good := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Input []string `json:"input"`
		}
		json.NewDecoder(r.Body).Decode(&req)
		data := make([]map[string]any, len(req.Input))
		for i := range req.Input {
			data[i] = map[string]any{"index": i, "embedding": []float64{0, 1}}
		}
		json.NewEncoder(w).Encode(map[string]any{"data": data})
	}))
	defer good.Close()
	const first = "test/one"
	lib := filepath.Join(t.TempDir(), ".extdb")
	opts := ConvertOptions{Dir: lib, Source: src, GufiBin: bin, Vectors: true,
		Endpoint: &embed.OpenAI{BaseURL: good.URL, Model: first, Client: good.Client()}, EmbedModel: first}
	if _, err := ConvertTree(context.Background(), tree, opts); err != nil {
		t.Fatal(err)
	}
	bad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "overloaded", http.StatusServiceUnavailable)
	}))
	defer bad.Close()
	opts.Endpoint = &embed.OpenAI{BaseURL: bad.URL, Model: "test/two", Client: bad.Client(), Retries: -1}
	opts.EmbedModel = "test/two"
	if _, err := ConvertTree(context.Background(), tree, opts); err == nil {
		t.Fatal("a failed endpoint switch converted without an error")
	}
	rec := ReadRecord(lib)
	if rec.EmbedModel != first || rec.EmbedEndpoint != good.URL {
		t.Errorf("record after the failed switch %+v, want %s at %s", rec, first, good.URL)
	}
	lim := searchLimits()
	q := []gufi.QueryVector{{Pattern: first, Hex: strings.ToUpper(hex.EncodeToString(vec2(0, 1)))}}
	if got := walk(t, bin, tree, "nothing-by-name", lim, q, "vector"); len(got) == 0 || !strings.HasPrefix(got[0], "heron.txt:") {
		t.Errorf("the old model's vectors after the failed switch: %v", got)
	}
}

// With vectors left out (EXTDB_VECTORS=0), the text moves and the vectors
// stay in the Studio's own tables, which the walk still reads.
func TestConvertTreeTextAlone(t *testing.T) {
	bin := convertBin(t)
	_, tree := studioTree(t, bin, map[string]string{"heron.txt": "the heron colony nests by the river"}, nil, map[string]int{"heron.txt": 3})
	rep, err := ConvertTree(context.Background(), tree, ConvertOptions{Dir: filepath.Join(t.TempDir(), "x"), Fsid: "box:/data", GufiBin: bin})
	if err != nil || rep.Format != Prefix || rep.Vectors != 0 || !rep.VectorsKept || rep.Fsid != "box:/data" {
		t.Fatalf("%+v %v", rep, err)
	}
	if got := tablesOf(t, filepath.Join(tree, "db.db")); fmt.Sprint(got) != "[gchunks gvec gvecmodel]" {
		t.Errorf("tables %v", got)
	}
	lim := searchLimits()
	if got := walk(t, bin, tree, "heron", lim, nil, "fts"); len(got) != 1 {
		t.Errorf("words: %v", got)
	}
	lim.StudioVectors = true
	q := []gufi.QueryVector{{Pattern: "minilm384", Hex: strings.ToUpper(hex.EncodeToString(vecOf(3)))}}
	if got := walk(t, bin, tree, "nothing-by-name", lim, q, "vector"); len(got) != 1 {
		t.Errorf("meaning from gvec: %v", got)
	}
}

// A machine whose gufi_query cannot read the shards keeps the index in the
// Studio's tables: the shards written are removed, nothing is dropped, and
// the report says why in one line.
func TestConvertTreeFallsBack(t *testing.T) {
	bin := convertBin(t)
	_, tree := studioTree(t, bin, map[string]string{"heron.txt": "the heron colony"}, nil, map[string]int{"heron.txt": 3})
	old := filepath.Join(t.TempDir(), "bin")
	os.MkdirAll(old, 0o755)
	os.Symlink(filepath.Join(bin, "gufi_sqlite3"), filepath.Join(old, "gufi_sqlite3"))
	os.WriteFile(filepath.Join(old, "gufi_query"), []byte("#!/bin/sh\necho \"gufi_query: unrecognized option '--external-copy'\" >&2\nexit 1\n"), 0o755)
	lib := filepath.Join(t.TempDir(), "lib")
	rep, err := ConvertTree(context.Background(), tree, ConvertOptions{Dir: lib, Fsid: "box:/data", GufiBin: old, Vectors: true})
	if err == nil || rep.Format != LegacyPrefix || !strings.Contains(rep.Why, "cannot read GUFI's common external databases: gufi_query: unrecognized option") || strings.Contains(rep.Why, "\n") {
		t.Fatalf("%+v %v", rep, err)
	}
	if got := tablesOf(t, filepath.Join(tree, "db.db")); fmt.Sprint(got) != "[gchunks gvec gvecmodel words]" {
		t.Errorf("tables %v", got)
	}
	if got := shardsIn(t, tree); len(got) != 0 {
		t.Errorf("shards left: %v", got)
	}
	if ReadRecord(lib).Format != "" {
		t.Errorf("recorded as converted")
	}
	var n int
	db, _ := sql.Open("sqlite", "file:"+filepath.Join(tree, "db.db")+"?mode=ro")
	db.QueryRow("SELECT count(*) FROM words").Scan(&n)
	db.Close()
	if n != 1 {
		t.Errorf("words rows %d", n)
	}
}

// A system with no gufi_sqlite3 to write ext_vectors moves the text and
// keeps the vectors in the Studio's tables, and says so.
func TestConvertTreeWithoutGufiSqlite3(t *testing.T) {
	bin := convertBin(t)
	_, tree := studioTree(t, bin, map[string]string{"heron.txt": "the heron colony nests by the river"}, nil, map[string]int{"heron.txt": 3})
	nosql := filepath.Join(t.TempDir(), "bin")
	os.MkdirAll(nosql, 0o755)
	os.Symlink(filepath.Join(bin, "gufi_query"), filepath.Join(nosql, "gufi_query"))
	rep, err := ConvertTree(context.Background(), tree, ConvertOptions{Dir: filepath.Join(t.TempDir(), ".extdb"), Fsid: "box:/data", GufiBin: nosql, Vectors: true})
	if err != nil || rep.Format != Prefix || rep.Vectors != 0 || !rep.VectorsKept || !strings.Contains(rep.Error, "no gufi_sqlite3") {
		t.Fatalf("%+v %v", rep, err)
	}
	if got := tablesOf(t, filepath.Join(tree, "db.db")); fmt.Sprint(got) != "[gchunks gvec gvecmodel]" {
		t.Errorf("tables %v", got)
	}
}

func TestFsidFolderIsTheLocalOne(t *testing.T) {
	for in, want := range map[string]string{"laptop:/System/Volumes/Data": "laptop_system_volumes_data", "Box:/": "box", "": "bucket"} {
		if got := FsidFolder(in); got != want {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
	}
}

// The meaning map of a library on another system reads a converted index's
// vectors from ext_vectors (source "ext"): its count, the files' mean
// vectors and the nearest files, as remoteMap runs them there.
func TestConvertedTreeMeaningMap(t *testing.T) {
	bin := convertBin(t)
	src, tree := studioTree(t, bin, map[string]string{"heron.txt": "the heron colony", "sub/budget.txt": "budget for the observatory", "plain.txt": "no vectors"},
		nil, map[string]int{"heron.txt": 3, "sub/budget.txt": 7})
	if _, err := ConvertTree(context.Background(), tree, ConvertOptions{Dir: filepath.Join(t.TempDir(), ".extdb"), Source: src, GufiBin: bin, Vectors: true}); err != nil {
		t.Fatal(err)
	}
	ext := `^ext_(ur|gr|or|[0-9]+_[0-9]+)\.db$`
	run := func(stages []string) [][]string {
		t.Helper()
		args := append([]string{"-n", "2", "-d", "\x1e", "-a", "1", "--no-print-sql-on-err"}, stages...)
		out, err := exec.Command(filepath.Join(bin, "gufi_query"), append(args, tree)...).Output()
		if err != nil {
			t.Fatalf("gufi_query: %v", err)
		}
		var rows [][]string
		for _, l := range strings.Split(strings.TrimSpace(string(out)), "\n") {
			if l != "" {
				rows = append(rows, strings.Split(l, "\x1e"))
			}
		}
		return rows
	}
	count := run(maps.CountStages(&ext))
	if len(count) != 1 || count[0][0] != "x" || count[0][1] != DefaultModelName || count[0][2] != "2" || count[0][3] != "2" {
		t.Fatalf("count: %q", count)
	}
	fetch, err := maps.FetchStages(DefaultModelName, "ext", maps.HashRange, maps.HashRange, &ext)
	if err != nil {
		t.Fatal(err)
	}
	got := run(fetch)
	if len(got) != 2 {
		t.Fatalf("fetch: %q", got)
	}
	texts := map[string]string{}
	for _, r := range got {
		texts[filepath.Base(r[1])] = r[4]
	}
	if texts["heron.txt"] != "the heron colony" || texts["budget.txt"] != "budget for the observatory" {
		t.Errorf("fetch texts: %v", texts)
	}
	near, err := maps.NeighborStages(DefaultModelName, "ext", hex.EncodeToString(vecOf(7)), 2, &ext)
	if err != nil {
		t.Fatal(err)
	}
	if n := run(near); len(n) != 2 || filepath.Base(n[0][0]) != "budget.txt" || filepath.Base(n[1][0]) != "heron.txt" {
		t.Errorf("neighbors: %q", n)
	}
}

// The query builder's text condition on a converted library reads the
// folders' ext_bm25 (Planner.ExtText): the files with every word, each
// once, with no words table left to read.
func TestConvertedTreeBuilderText(t *testing.T) {
	bin := convertBin(t)
	src, tree := studioTree(t, bin, map[string]string{"heron.txt": "the heron colony by the river", "sub/river.txt": "river survey", "sub/budget.txt": "budget"}, nil, nil)
	if _, err := ConvertTree(context.Background(), tree, ConvertOptions{Dir: filepath.Join(t.TempDir(), ".extdb"), Source: src, GufiBin: bin}); err != nil {
		t.Fatal(err)
	}
	p := gufi.Planner{ExtText: true, External: `^ext_(ur|gr|or|[0-9]+_[0-9]+)\.db$`}
	for _, c := range []struct{ q, want string }{{"river", "heron.txt river.txt"}, {"heron river", "heron.txt"}, {"budget", "budget.txt"}, {"nothing", ""}} {
		plan, err := p.Builder(gufi.BuilderPayload{Source: "files", Filters: []byte(`[{"field":"text","op":"match","value":"` + c.q + `"}]`)})
		if err != nil {
			t.Fatal(err)
		}
		if len(plan.Stages.X) != 1 || plan.External == "" {
			t.Fatalf("plan %+v", plan)
		}
		args := append(append([]string{}, plan.Args()...), "--no-print-sql-on-err", tree)
		out, err := exec.Command(filepath.Join(bin, "gufi_query"), args...).Output()
		if err != nil {
			t.Fatalf("%s: gufi_query: %v", c.q, err)
		}
		var got []string
		for _, l := range strings.Split(strings.TrimSpace(string(out)), "\n") {
			if l != "" {
				got = append(got, filepath.Base(strings.Split(l, gufi.Delim)[0]))
			}
		}
		sort.Strings(got)
		if strings.Join(got, " ") != c.want {
			t.Errorf("%q: %v, want %q", c.q, got, c.want)
		}
	}
}

// A library converted before has its shards written again only in the
// folders that hold the Studio's tables (an index pass wrote them) or no
// shard yet: with nothing changed, no shard is written.
func TestConvertTreeWritesOnlyTheFoldersThatChanged(t *testing.T) {
	bin := convertBin(t)
	files := map[string]string{"heron.txt": "the heron colony", "kestrel.txt": "kestrel survey", "sub/budget.txt": "budget for the observatory", "sub/plover.txt": "plover chicks"}
	src, tree := studioTree(t, bin, files, nil, map[string]int{"heron.txt": 3, "sub/budget.txt": 7})
	o := ConvertOptions{Dir: filepath.Join(t.TempDir(), ".extdb"), Source: src, GufiBin: bin, Vectors: true}
	if rep, err := ConvertTree(context.Background(), tree, o); err != nil || rep.Files != 4 {
		t.Fatalf("%v (%+v)", err, rep)
	}
	sub := filepath.Join(tree, "sub")
	shards := func() map[string]os.FileInfo {
		out := map[string]os.FileInfo{}
		for _, d := range []string{tree, sub} {
			for _, s := range shardsIn(t, d) {
				fi, err := os.Stat(filepath.Join(d, s))
				if err != nil {
					t.Fatal(err)
				}
				out[filepath.Join(d, s)] = fi
			}
		}
		return out
	}
	before := shards()
	rep, err := ConvertTree(context.Background(), tree, o)
	if err != nil || rep.Files != 4 || rep.Shards != len(before) || rep.Vectors != 2 || rep.Error != "" {
		t.Fatalf("nothing changed: %v (%+v)", err, rep)
	}
	for p, fi := range shards() {
		if !os.SameFile(fi, before[p]) {
			t.Errorf("nothing changed, yet %s was written again", p)
		}
	}
	// A folder with no shard (gone, say) gets them; the other keeps its own.
	for _, s := range shardsIn(t, sub) {
		os.Remove(filepath.Join(sub, s))
	}
	rep, err = ConvertTree(context.Background(), tree, o)
	if err != nil || rep.Files != 4 || rep.Vectors != 2 || rep.Error != "" {
		t.Fatalf("one folder without shards: %v (%+v)", err, rep)
	}
	after := shards()
	if len(shardsIn(t, sub)) == 0 {
		t.Fatal("the folder without shards got none")
	}
	for _, s := range shardsIn(t, tree) {
		p := filepath.Join(tree, s)
		if !os.SameFile(after[p], before[p]) {
			t.Errorf("%s was written again", p)
		}
	}
	// A shard cut short by hand is written again, and the write ends well.
	cut := filepath.Join(tree, shardsIn(t, tree)[0])
	if err := os.Truncate(cut, 100); err != nil {
		t.Fatal(err)
	}
	rep, err = ConvertTree(context.Background(), tree, o)
	if err != nil || rep.Files != 4 || rep.Vectors != 2 || rep.Error != "" {
		t.Fatalf("a shard cut short: %v (%+v)", err, rep)
	}
	if _, _, ok := shardReads(cut); !ok {
		t.Error("the shard cut short was not written again")
	}
	// One edited by hand so that it holds files but no text: written again.
	db, err := sql.Open("sqlite", sqliteuri.File(cut, ""))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("DROP TABLE ext_bm25"); err != nil {
		t.Fatal(err)
	}
	db.Close()
	rep, err = ConvertTree(context.Background(), tree, o)
	if err != nil || rep.Files != 4 || rep.Vectors != 2 || rep.Error != "" {
		t.Fatalf("a shard with no text: %v (%+v)", err, rep)
	}
	db, _ = sql.Open("sqlite", sqliteuri.File(cut, "mode=ro"))
	var n int
	db.QueryRow("SELECT count(*) FROM sqlite_master WHERE name = 'ext_bm25'").Scan(&n)
	db.Close()
	if n != 1 {
		t.Error("the shard with no text was not written again")
	}
	// One whose fts table is gone though the table of its chunks is there:
	// search by words cannot read it, so it is written again.
	db, _ = sql.Open("sqlite", sqliteuri.File(cut, ""))
	db.SetMaxOpenConns(1)
	if _, err := db.Exec("PRAGMA writable_schema = ON; DELETE FROM sqlite_master WHERE name = 'ext_bm25'; PRAGMA writable_schema = OFF;"); err != nil {
		t.Fatal(err)
	}
	db.Close()
	db, _ = sql.Open("sqlite", sqliteuri.File(cut, "mode=ro"))
	var content int
	db.QueryRow("SELECT count(*) FROM ext_bm25_content").Scan(&content)
	db.QueryRow("SELECT count(*) FROM sqlite_master WHERE name = 'ext_bm25'").Scan(&n)
	db.Close()
	if content == 0 || n != 0 {
		t.Fatalf("the shard was not left with chunks (%d) and no fts table (%d)", content, n)
	}
	if rep, err = ConvertTree(context.Background(), tree, o); err != nil || rep.Files != 4 || rep.Error != "" {
		t.Fatalf("a shard without its fts table: %v (%+v)", err, rep)
	}
	db, _ = sql.Open("sqlite", sqliteuri.File(cut, "mode=ro"))
	db.QueryRow("SELECT count(*) FROM sqlite_master WHERE name = 'ext_bm25'").Scan(&n)
	db.Close()
	if n != 1 {
		t.Error("the shard without its fts table was not written again")
	}
	// One whose vectors do not read: written again.
	var vecShard string
	for _, d := range []string{tree, sub} {
		for _, s := range shardsIn(t, d) {
			if _, v, _ := shardReads(filepath.Join(d, s)); v {
				vecShard = filepath.Join(d, s)
			}
		}
	}
	if vecShard == "" {
		t.Fatal("no shard with vectors")
	}
	db, _ = sql.Open("sqlite", sqliteuri.File(vecShard, ""))
	if _, err := db.Exec("DROP TABLE ext_vectors_rowids"); err != nil {
		t.Fatal(err)
	}
	db.Close()
	rep, err = ConvertTree(context.Background(), tree, o)
	if err != nil || rep.Files != 4 || rep.Vectors != 2 || rep.Error != "" {
		t.Fatalf("a shard whose vectors do not read: %v (%+v)", err, rep)
	}
	db, _ = sql.Open("sqlite", sqliteuri.File(vecShard, "mode=ro"))
	db.QueryRow("SELECT count(*) FROM sqlite_master WHERE name = 'ext_vectors_rowids'").Scan(&n)
	db.Close()
	if n != 1 {
		t.Error("the shard whose vectors did not read was not written again")
	}
	// A record deleted from a shard by hand: written again.
	db, _ = sql.Open("sqlite", sqliteuri.File(filepath.Join(sub, shardsIn(t, sub)[0]), ""))
	if _, err := db.Exec("DELETE FROM ext_assets WHERE rowid = (SELECT min(rowid) FROM ext_assets)"); err != nil {
		t.Fatal(err)
	}
	db.Close()
	if rep, err = ConvertTree(context.Background(), tree, o); err != nil || rep.Files != 4 || rep.Error != "" {
		t.Fatalf("a record deleted from a shard: %v (%+v)", err, rep)
	}
	// One whose ext_vectors is gone whole, as v1.235 wrote shards without
	// them: the spread tree has its files' vectors, so it gets them back.
	if out, err := exec.Command(filepath.Join(bin, "gufi_sqlite3"), vecShard, "DROP VIEW IF EXISTS ext_vectors_v; DROP TABLE ext_vectors;").CombinedOutput(); err != nil || strings.Contains(string(out), "Error") {
		t.Fatalf("dropping ext_vectors: %v %s", err, out)
	}
	if _, v, ok := shardReads(vecShard); v || !ok {
		t.Fatalf("ext_vectors still there (%v) or the shard does not read (%v)", v, ok)
	}
	if rep, err = ConvertTree(context.Background(), tree, o); err != nil || rep.Vectors != 2 || rep.Error != "" {
		t.Fatalf("a shard without ext_vectors: %v (%+v)", err, rep)
	}
	if _, v, _ := shardReads(vecShard); !v {
		t.Error("the shard without ext_vectors did not get them back")
	}
	// db.db written again with no Studio tables (by GUFI alone, say): a
	// mode that puts a file in another shard, an mtime that no longer
	// matches its text, a file gone. The folder is written as db.db has it.
	idx := filepath.Join(tree, "db.db")
	db, _ = sql.Open("sqlite", sqliteuri.File(idx, ""))
	for _, q := range []string{"UPDATE entries SET mode = (mode & ~511) WHERE name = 'heron.txt'", "UPDATE entries SET mtime = mtime + 60 WHERE name = 'kestrel.txt'"} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	db.Close()
	if rep, err = ConvertTree(context.Background(), tree, o); err != nil || rep.Error != "" {
		t.Fatalf("db.db changed: %v (%+v)", err, rep)
	}
	inShard := func(dir, shard, name string) bool {
		db, _ := sql.Open("sqlite", sqliteuri.File(filepath.Join(dir, "db.db"), "mode=ro"))
		var ino string
		db.QueryRow("SELECT inode FROM entries WHERE name = ?", name).Scan(&ino)
		db.Close()
		db, _ = sql.Open("sqlite", sqliteuri.File(filepath.Join(dir, shard), "mode=ro"))
		defer db.Close()
		var k int
		db.QueryRow("SELECT count(*) FROM ext_assets WHERE CAST(inode AS TEXT) = ?", ino).Scan(&k)
		return k > 0
	}
	if inShard(tree, ShardName(Prefix, ReadUser, 0, 0), "heron.txt") {
		t.Error("a file no one may read now is still in the shard its owner's folder may read")
	}
	moved := false
	for _, s := range shardsIn(t, tree) {
		moved = moved || (s != ShardName(Prefix, ReadUser, 0, 0) && inShard(tree, s, "heron.txt"))
	}
	if !moved {
		t.Error("the file no one may read is in no shard of its own")
	}
	if inShard(tree, ShardName(Prefix, ReadUser, 0, 0), "kestrel.txt") {
		t.Error("a file whose mtime changed keeps the text of the one before")
	}
	if rep.Files != 3 {
		t.Errorf("%d files after db.db changed, want 3 (%+v)", rep.Files, rep)
	}
	db, _ = sql.Open("sqlite", sqliteuri.File(idx, ""))
	db.Exec("DELETE FROM entries WHERE name = 'heron.txt'")
	db.Close()
	if rep, err = ConvertTree(context.Background(), tree, o); err != nil || rep.Files != 2 || rep.Error != "" {
		t.Fatalf("a file gone from db.db: %v (%+v)", err, rep)
	}
}

// As root, where each shard is given the owner and group of its files: a
// library of files of two owners and two groups has its shards so owned,
// and a second write with nothing changed writes none of them.
func TestConvertTreeAsRootKeepsShardsOfManyOwners(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("needs root, to give shards away")
	}
	bin := convertBin(t)
	files := map[string]string{"a.txt": "heron colony", "b.txt": "kestrel survey", "c.txt": "plover chicks", "d.txt": "budget for the observatory", "e.txt": "tern nesting"}
	src, tree := studioTree(t, bin, files, nil, map[string]int{"a.txt": 1, "c.txt": 2})
	// Two owners and two groups, as a GUFI run as root records them:
	// owner-only files of each, one the folder's group may read, one
	// anyone may.
	var dgid int64
	idx := filepath.Join(tree, "db.db")
	db, _ := sql.Open("sqlite", sqliteuri.File(idx, ""))
	db.QueryRow("SELECT gid FROM summary WHERE isroot = 1").Scan(&dgid)
	for _, q := range []string{
		"UPDATE entries SET uid = 4101, gid = 4201, mode = 33152 WHERE name = 'a.txt'",
		"UPDATE entries SET uid = 4102, gid = 4202, mode = 33152 WHERE name = 'b.txt'",
		fmt.Sprintf("UPDATE entries SET uid = 4101, gid = %d, mode = 33184 WHERE name = 'c.txt'", dgid),
		"UPDATE entries SET uid = 4102, gid = 4202, mode = 33188 WHERE name IN ('d.txt', 'e.txt')",
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	db.Close()
	o := ConvertOptions{Dir: filepath.Join(t.TempDir(), ".extdb"), Source: src, GufiBin: bin, Vectors: true}
	if rep, err := ConvertTree(context.Background(), tree, o); err != nil || rep.Files != 5 || rep.Error != "" {
		t.Fatalf("%v (%+v)", err, rep)
	}
	before := map[string]os.FileInfo{}
	for _, s := range shardsIn(t, tree) {
		fi, err := os.Stat(filepath.Join(tree, s))
		if err != nil {
			t.Fatal(err)
		}
		before[s] = fi
	}
	want := map[string][2]int64{ShardName(Prefix, ReadNone, 4101, 4201): {4101, 4201}, ShardName(Prefix, ReadNone, 4102, 4202): {4102, 4202}, ShardName(Prefix, ReadGroup, 0, 0): {4101, dgid}, ShardName(Prefix, ReadOther, 0, 0): {4102, 4202}}
	if len(before) != len(want) {
		t.Fatalf("shards %v, want %v", before, want)
	}
	for s, ug := range want {
		fi, ok := before[s]
		if !ok {
			t.Fatalf("no shard %s (%v)", s, before)
		}
		if uid, gid, _ := ownerOf(fi); uid != ug[0] || gid != ug[1] {
			t.Errorf("%s is owned by %d:%d, want %d:%d", s, uid, gid, ug[0], ug[1])
		}
	}
	rep, err := ConvertTree(context.Background(), tree, o)
	if err != nil || rep.Files != 5 || rep.Shards != 4 || rep.Error != "" {
		t.Fatalf("again: %v (%+v)", err, rep)
	}
	for s, fi := range before {
		now, err := os.Stat(filepath.Join(tree, s))
		if err != nil || !os.SameFile(now, fi) {
			t.Errorf("nothing changed, yet %s was written again", s)
		}
	}
}
