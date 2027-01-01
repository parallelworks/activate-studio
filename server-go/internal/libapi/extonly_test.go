package libapi

import (
	"context"
	"encoding/json"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/extdb"
	"github.com/parallelworks/activate-studio/server-go/internal/gufitrace"
	"github.com/parallelworks/activate-studio/server-go/internal/libraries"
	"github.com/parallelworks/activate-studio/server-go/internal/search"
)

var studioTableRe = regexp.MustCompile(`\b(words|wordf|gvec|gchunks|gvecmodel)\b`)

// studioTablesLeft are the db.db files of a tree that still hold any of
// the Studio's own text or vector tables.
func studioTablesLeft(t *testing.T, tree string) []string {
	t.Helper()
	var out []string
	filepath.WalkDir(tree, func(p string, d os.DirEntry, err error) error {
		if err == nil && d.Name() == "db.db" {
			if own, err := extdb.StudioTables(p); err != nil || len(own) > 0 {
				rel, _ := filepath.Rel(tree, p)
				out = append(out, rel)
			}
		}
		return nil
	})
	return out
}

// conceptVector is conceptEmbed's vector of a text naming concept c, as a
// vec0 JSON array.
func conceptVector(c int) string {
	v := make([]float64, 384)
	v[c], v[383] = 1, 0.05
	n := math.Sqrt(1 + 0.05*0.05)
	s := make([]string, 384)
	for i, x := range v {
		s[i] = strconv.FormatFloat(x/n, 'f', -1, 64)
	}
	return "[" + strings.Join(s, ",") + "]"
}

// addVectors gives a file of a built index two passages and their vectors
// for search by meaning, as its embedder would write them.
func addVectors(t *testing.T, tree, name string, concept int) {
	t.Helper()
	var dir string
	var ino uint64
	extdb.WalkIndex(tree, func(d string, files []extdb.IndexEntry) error {
		for _, e := range files {
			if e.Name == name {
				dir, ino = d, e.Inode
			}
		}
		return nil
	})
	if ino == 0 {
		t.Fatalf("%s is not in the index", name)
	}
	in := strconv.FormatUint(ino, 10)
	q := strings.Join([]string{
		"DROP TABLE IF EXISTS gchunks; DROP TABLE IF EXISTS gvec; DROP TABLE IF EXISTS gvecmodel;",
		"CREATE TABLE gchunks (cid INTEGER PRIMARY KEY, tinode TEXT, fname TEXT, seq INTEGER, ctext TEXT, h TEXT);",
		"INSERT INTO gchunks VALUES (1, '" + in + "', '" + name + "', 0, 'first', 'h1'), (2, '" + in + "', '" + name + "', 1, 'second', 'h2');",
		"CREATE VIRTUAL TABLE gvec USING vec0(cid INTEGER PRIMARY KEY, fp384 float[384]);",
		"INSERT INTO gvec VALUES (1, '" + conceptVector(concept) + "'), (2, '" + conceptVector(concept) + "');",
		"CREATE TABLE gvecmodel (model TEXT); INSERT INTO gvecmodel VALUES ('minilm-l6-mean-int8');",
	}, "\n")
	if out, err := exec.Command(filepath.Join(testGufi, "gufi_sqlite3"), filepath.Join(tree, filepath.FromSlash(dir), "db.db"), q).CombinedOutput(); err != nil || strings.Contains(string(out), "Error") {
		t.Fatalf("vectors for %s: %s %v", name, out, err)
	}
}

// onlyNoVectors matches the one table a walk may miss in a library in
// GUFI's format: ext_vectors, which a shard whose files have no vectors
// does not have (docs/EXTDB-PREVIEW.md, Pointing GUFI's tools at it).
var onlyNoVectors = regexp.MustCompile(`no such table: extdb\.ext_vectors\b`)

// tracedNoStudio runs f under a trace and fails where any GUFI command it
// ran sent a statement to the Studio's own tables or met a missing table
// other than a shard's ext_vectors.
func tracedNoStudio(t *testing.T, what string, f func(ctx context.Context)) {
	t.Helper()
	ctx, cmds := gufitrace.Start(context.Background(), "search")
	f(ctx)
	list := cmds()
	if len(list) == 0 {
		t.Fatalf("%s: no GUFI command was traced", what)
	}
	for _, c := range list {
		if m := studioTableRe.FindString(c.Command); m != "" {
			t.Errorf("%s: a statement reads %s: %s", what, m, c.Command)
		}
		if c.Expected > 0 && !onlyNoVectors.MatchString(c.ExpectedExample) {
			t.Errorf("%s: missing tables (%d expected, %s)", what, c.Expected, c.ExpectedExample)
		}
		if c.Stderr != nil {
			for _, l := range strings.Split(*c.Stderr, "\n") {
				if strings.Contains(strings.ToLower(l), "no such table") && !onlyNoVectors.MatchString(l) {
					t.Errorf("%s: %s", what, l)
				}
			}
		}
	}
}

// wordHits are the files a search finds by their words or names, sorted.
func (f *buildFixture) wordHits(q, lib string) []string {
	f.t.Helper()
	var out []string
	for p, ks := range f.kinds(q, lib) {
		if slices.Contains(ks, "fts") || slices.Contains(ks, "name") {
			out = append(out, p)
		}
	}
	slices.Sort(out)
	return out
}

// shardTimes are the modification times of the shards of an index tree,
// by path.
func shardTimes(t *testing.T, tree string) map[string]time.Time {
	t.Helper()
	out := map[string]time.Time{}
	filepath.WalkDir(tree, func(p string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() && extName.MatchString(d.Name()) {
			if st, err := os.Stat(p); err == nil {
				rel, _ := filepath.Rel(tree, p)
				out[rel] = st.ModTime()
			}
		}
		return nil
	})
	return out
}

// A folder library written in GUFI's format keeps its text and vectors in
// its shards alone: once they are written and read back, its db.db files
// lose the Studio's words, gchunks, gvec and gvecmodel. Search by words and
// by meaning, the Query page's text condition and a file's indexed text
// read the shards, with nothing sent to the tables that went. A sync
// writes the Studio's tables of the folders it indexes again, and the
// write after it puts those folders alone into their shards and drops
// them; the other folders' shards stay as they were. With the preview off
// the library stays so.
func TestExtdbPreviewFolderKeepsItsTextInItsShardsAlone(t *testing.T) {
	if out, err := exec.Command(filepath.Join(testGufi, "gufi_sqlite3"), ":memory:", "SELECT vec_version();").CombinedOutput(); err != nil || strings.Contains(string(out), "Error") {
		t.Skip("no gufi_sqlite3 with sqlite-vec")
	}
	unsetVectorsEnv(t)
	f := newBuildFixture(t)
	f.s.Engine.Embed = conceptEmbed{}
	src := filepath.Join(f.dir, "papers")
	put(t, filepath.Join(src, "a", "okapi.md"), "# Okapi\n\nnotes on the okapi enclosure\n")
	put(t, filepath.Join(src, "b.txt"), "quarterly figures for the kestrel survey")
	put(t, filepath.Join(src, "c", "d", "heron.md"), "the grey heron colony by the river")
	code, b := f.call("POST", "/api/libraries/build", map[string]any{"sourceRoot": src, "indexRoot": filepath.Join(f.dir, "indexes", "papers"), "label": "Papers", "create": true})
	if code != 200 {
		t.Fatalf("build: %d %v", code, b)
	}
	id := b["library"].(map[string]any)["id"].(string)
	f.waitReady(id)
	tree := f.library(id)["indexRoot"].(string)
	addVectors(t, tree, "okapi.md", 1)
	if left := studioTablesLeft(t, tree); len(left) == 0 {
		t.Fatal("the build wrote none of the Studio's tables")
	}

	f.setPreview(true)
	if code, b := f.call("POST", "/api/extdb/"+id+"/write", nil); code != 200 {
		t.Fatalf("write now: %d %v", code, b)
	}
	st := f.waitExtWrite(id)
	if st["files"] != float64(3) || st["vectors"] != float64(1) || st["error"] != nil || st["extOnly"] != true {
		t.Fatalf("written: %v", st)
	}
	if left := studioTablesLeft(t, tree); len(left) > 0 {
		t.Fatalf("the Studio's tables left after the write: %v", left)
	}
	var rec extRecord
	raw, _ := os.ReadFile(filepath.Join(f.s.builds.extDir(id), "extdb.json"))
	if json.Unmarshal(raw, &rec) != nil || !rec.ExtOnly || rec.Dropped < 3 {
		t.Fatalf("record: %s", raw)
	}

	// Its probe, once the whole tree is counted, finds the text and vectors
	// in the shards alone.
	scope := func() libraries.Library {
		t.Helper()
		f.s.Reg.StaleProbe(tree)
		if _, err := f.s.Reg.Probe(context.Background(), tree); err != nil {
			t.Fatal(err)
		}
		f.s.Reg.CountedForTests()
		libs, _, err := f.s.Reg.Scope(context.Background(), []string{id}, libraries.ViewerOf(""), "kb")
		if err != nil || len(libs) != 1 {
			t.Fatalf("scope: %v %v", libs, err)
		}
		return libs[0]
	}
	lib := scope()
	if !lib.ExtText || !lib.ExtVectorsOnly || !lib.Caps.FullText {
		t.Fatalf("caps: ext text %v, ext vectors only %v, %+v", lib.ExtText, lib.ExtVectorsOnly, lib.Caps)
	}
	libs := []libraries.Library{lib}
	e := f.s.Engine
	words := func(ctx context.Context, q string) []string {
		var got []string
		for _, h := range e.SearchScope(ctx, libs, q, 10, search.ScopeOpts{DeadlineMs: -1}) {
			got = append(got, h.Name)
		}
		return got
	}
	tracedNoStudio(t, "words", func(ctx context.Context) {
		if got := words(ctx, "kestrel"); !slices.Equal(got, []string{"b.txt"}) {
			t.Errorf("words: %v", got)
		}
	})
	tracedNoStudio(t, "meaning", func(ctx context.Context) {
		var got []string
		for _, h := range e.SearchScope(ctx, libs, "whale", 10, search.ScopeOpts{Semantic: true, DeadlineMs: -1}) {
			if slices.Contains(h.Kinds, "vector") {
				got = append(got, h.Name)
			}
		}
		if !slices.Equal(got, []string{"okapi.md"}) {
			t.Errorf("meaning: %v", got)
		}
	})
	tracedNoStudio(t, "indexed text", func(ctx context.Context) {
		if got := e.IndexedTextState(ctx, tree, filepath.Join("c", "d"), "heron.md"); got.State != "text" || !strings.Contains(got.Text, "heron colony") {
			t.Errorf("indexed text: %+v", got)
		}
	})
	tracedNoStudio(t, "query page", func(ctx context.Context) {
		body := `{"library":"` + id + `","builder":{"source":"files","filters":[{"field":"text","op":"match","value":"kestrel"}],"groupBy":"none","sort":"name","dir":"asc","limit":10}}`
		r, err := e.QueryScope(ctx, []byte(body), libraries.ViewerOf(""), "kb")
		if err != nil {
			t.Fatalf("query: %v", err)
		}
		if len(r.Rows) != 1 || filepath.Base(r.Rows[0][0]) != "b.txt" {
			t.Errorf("query page: %v", r.Rows)
		}
	})

	// A sync of one folder: its tables are written again, then put into its
	// shards and dropped; every other folder's shards stay as they were.
	before := shardTimes(t, tree)
	time.Sleep(1100 * time.Millisecond)
	put(t, filepath.Join(src, "c", "d", "osprey.md"), "the osprey nest count")
	changed, err := f.s.builds.sync(id)
	if err != nil || len(changed) == 0 {
		t.Fatalf("sync: %v %v", changed, err)
	}
	for i := 0; i < 300; i++ {
		if st = f.extStatus(id); st["files"] == float64(4) && st["writing"] == false && len(studioTablesLeft(t, tree)) == 0 {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if st["files"] != float64(4) || st["error"] != nil {
		t.Fatalf("after the sync: %v", st)
	}
	if left := studioTablesLeft(t, tree); len(left) > 0 {
		t.Fatalf("the Studio's tables left after the sync: %v", left)
	}
	after := shardTimes(t, tree)
	for p, at := range before {
		if strings.HasPrefix(p, filepath.Join("c", "d")+string(filepath.Separator)) {
			continue
		}
		if !after[p].Equal(at) {
			t.Errorf("%s was written again by a sync of c/d", p)
		}
	}
	if got := f.wordHits("osprey", id); !slices.Equal(got, []string{"c/d/osprey.md"}) {
		t.Fatalf("the new file: %v", got)
	}
	for q, want := range map[string]string{"heron": "c/d/heron.md", "kestrel": "b.txt", "okapi": "a/okapi.md"} {
		if got := f.wordHits(q, id); !slices.Equal(got, []string{want}) {
			t.Fatalf("after the sync, %s: %v", q, got)
		}
	}
	if got := f.kinds("whale", id); !slices.Contains(got["a/okapi.md"], "vector") {
		t.Fatalf("by meaning after the sync: %v", got)
	}

	// Off: it stays in GUFI's format alone, and a change is written so; the
	// vectors of a folder the sync did not index stay in its shards.
	f.setPreview(false)
	time.Sleep(1100 * time.Millisecond)
	put(t, filepath.Join(src, "tapir.md"), "the tapir trail")
	if _, err := f.s.builds.sync(id); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 300; i++ {
		if st = f.extStatus(id); st["files"] == float64(5) && st["writing"] == false && len(studioTablesLeft(t, tree)) == 0 {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if st["format"] != "ext" || st["files"] != float64(5) || st["vectors"] != float64(1) {
		t.Fatalf("off: %v", st)
	}
	if left := studioTablesLeft(t, tree); len(left) > 0 {
		t.Fatalf("the Studio's tables left with the preview off: %v", left)
	}
	if got := f.wordHits("tapir", id); !slices.Equal(got, []string{"tapir.md"}) {
		t.Fatalf("off, the new file: %v", got)
	}
}

// The main library: its write in GUFI's format runs as a job of its index
// (kind extdb), in turn with its syncs, and drops the Studio's tables once
// its shards are read back; an index job of one folder after it writes
// that folder's tables, and the next write puts them into its shards and
// drops them.
func TestExtdbPreviewMainLibraryKeepsItsTextInItsShardsAlone(t *testing.T) {
	f := newBuildFixture(t)
	put(t, filepath.Join(f.kb, "notes", "egret.md"), "# Egret\n\nthe little egret roost count\n")
	put(t, filepath.Join(f.kb, "plans", "budget.txt"), "the observatory budget")
	var kinds []string
	// The last id this start gave the test's own jobs: a start begins its
	// ids at a place of its own, so the jobs after it are found above it.
	last := 0
	job := func(path string) {
		t.Helper()
		code, b := f.call("POST", "/api/index/job", map[string]any{"path": path})
		if code != 200 {
			t.Fatalf("index job: %d %v", code, b)
		}
		id := int(b["id"].(float64))
		last = id
		for i := 0; i < 600; i++ {
			_, j := f.call("GET", "/api/index/job/"+strconv.Itoa(id), nil)
			if j["finishedAt"] != nil {
				return
			}
			time.Sleep(100 * time.Millisecond)
		}
		t.Fatal("the index job did not end")
	}
	written := func(files float64) map[string]any {
		t.Helper()
		var st map[string]any
		for i := 0; i < 300; i++ {
			if st = f.extStatus("kb"); st["format"] == "ext" && st["writing"] == false && (files == 0 || st["files"] == files) && len(studioTablesLeft(t, f.a.Cfg.GufiIndex)) == 0 {
				return st
			}
			time.Sleep(100 * time.Millisecond)
		}
		t.Fatalf("not written: %v, tables left %v", st, studioTablesLeft(t, f.a.Cfg.GufiIndex))
		return nil
	}
	job("")
	job("notes")
	job("plans")
	tree := f.a.Cfg.GufiIndex
	if left := studioTablesLeft(t, tree); len(left) == 0 {
		t.Fatal("the index holds none of the Studio's tables")
	}
	f.setPreview(true)
	if code, b := f.call("POST", "/api/extdb/kb/write", nil); code != 200 {
		t.Fatalf("write now: %d %v", code, b)
	}
	st := written(0)
	if st["extOnly"] != true || st["error"] != nil || st["files"].(float64) < 2 {
		t.Fatalf("written: %v", st)
	}
	n := st["files"].(float64)
	for id := last + 1; id < last+30; id++ {
		if code, j := f.call("GET", "/api/index/job/"+strconv.Itoa(id), nil); code == 200 {
			k, _ := j["kind"].(string)
			kinds = append(kinds, k)
		}
	}
	if !slices.Contains(kinds, "extdb") {
		t.Fatalf("no extdb job among %v", kinds)
	}
	before := shardTimes(t, tree)
	time.Sleep(1100 * time.Millisecond)
	put(t, filepath.Join(f.kb, "notes", "ibis.md"), "# Ibis\n\nthe glossy ibis flock\n")
	job("notes")
	written(n + 1)
	after := shardTimes(t, tree)
	for p, at := range before {
		if !strings.HasPrefix(p, "notes"+string(filepath.Separator)) && !after[p].Equal(at) {
			t.Errorf("%s was written again by an index job of notes", p)
		}
	}
	for q, want := range map[string]string{"ibis": "notes/ibis.md", "egret": "notes/egret.md", "observatory": "plans/budget.txt"} {
		if got := f.hits(q, "kb"); !slices.Equal(got, []string{want}) {
			t.Fatalf("%s: %v", q, got)
		}
	}
}

// A change of depth on a library in GUFI's format alone writes the
// Studio's tables of every folder again; the write after it puts them into
// the shards and drops them, and search finds every file as before.
func TestExtdbPreviewDepthChangeKeepsItInItsShardsAlone(t *testing.T) {
	f := newBuildFixture(t)
	src := filepath.Join(f.dir, "papers")
	put(t, filepath.Join(src, "a", "heron.md"), "# Heron\n\nnotes on the grey heron colony\n")
	put(t, filepath.Join(src, "b.txt"), "quarterly figures for the kestrel survey")
	code, b := f.call("POST", "/api/libraries/build", map[string]any{"sourceRoot": src, "indexRoot": filepath.Join(f.dir, "indexes", "papers"), "label": "Papers", "create": true})
	if code != 200 {
		t.Fatalf("build: %d %v", code, b)
	}
	id := b["library"].(map[string]any)["id"].(string)
	f.waitReady(id)
	tree := f.library(id)["indexRoot"].(string)
	f.setPreview(true)
	f.call("POST", "/api/extdb/"+id+"/write", nil)
	if st := f.waitExtWrite(id); st["extOnly"] != true {
		t.Fatalf("written: %v", st)
	}
	if code, b := f.call("PUT", "/api/libraries/"+id+"/depth", map[string]any{"depth": "text"}); code != 200 {
		t.Fatalf("depth: %d %v", code, b)
	}
	if _, err := f.s.builds.sync(id); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 300 && len(studioTablesLeft(t, tree)) > 0; i++ {
		time.Sleep(100 * time.Millisecond)
	}
	if left := studioTablesLeft(t, tree); len(left) > 0 {
		t.Fatalf("the Studio's tables left after the depth change: %v", left)
	}
	if st := f.waitExtWrite(id); st["files"] != float64(2) || st["error"] != nil {
		t.Fatalf("after the depth change: %v", st)
	}
	for q, want := range map[string]string{"heron": "a/heron.md", "kestrel": "b.txt"} {
		if got := f.hits(q, id); !slices.Equal(got, []string{want}) {
			t.Fatalf("%s: %v", q, got)
		}
	}
}

// With the preview on, a library built new is written in GUFI's format
// after its first build, and keeps its text in its shards alone.
func TestExtdbPreviewNewLibraryKeepsItsTextInItsShardsAlone(t *testing.T) {
	f := newBuildFixture(t)
	f.setPreview(true)
	src := filepath.Join(f.dir, "papers")
	put(t, filepath.Join(src, "a", "heron.md"), "# Heron\n\nnotes on the grey heron colony\n")
	put(t, filepath.Join(src, "b.txt"), "quarterly figures for the kestrel survey")
	code, b := f.call("POST", "/api/libraries/build", map[string]any{"sourceRoot": src, "indexRoot": filepath.Join(f.dir, "indexes", "papers"), "label": "Papers", "create": true})
	if code != 200 {
		t.Fatalf("build: %d %v", code, b)
	}
	id := b["library"].(map[string]any)["id"].(string)
	f.waitReady(id)
	tree := f.library(id)["indexRoot"].(string)
	var st map[string]any
	for i := 0; i < 300; i++ {
		if st = f.extStatus(id); st["extOnly"] == true && st["writing"] == false && len(studioTablesLeft(t, tree)) == 0 {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if st["extOnly"] != true || st["files"] != float64(2) || st["error"] != nil {
		t.Fatalf("not written: %v", st)
	}
	if left := studioTablesLeft(t, tree); len(left) > 0 {
		t.Fatalf("the Studio's tables left: %v", left)
	}
	for q, want := range map[string]string{"heron": "a/heron.md", "kestrel": "b.txt"} {
		if got := f.hits(q, id); !slices.Equal(got, []string{want}) {
			t.Fatalf("%s: %v", q, got)
		}
	}
}
