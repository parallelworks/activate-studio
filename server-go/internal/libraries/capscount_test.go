package libraries_test

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/gufi"
	"github.com/parallelworks/activate-studio/server-go/internal/libraries"
)

// What an index holds (words, vectors) is found by a sample of its folders'
// databases first, and what the sample misses is counted over the whole
// tree in the background. Until the count says, search looks there anyway:
// a library whose vectors sit in a few folders past the sample keeps its
// meaning results. Needs GUFI (STUDIO_GUFI_BIN, default /opt/gufi/bin).
func TestCapsPastTheSampleAreCounted(t *testing.T) {
	bin := os.Getenv("STUDIO_GUFI_BIN")
	if bin == "" {
		bin = "/opt/gufi/bin"
	}
	for _, tool := range []string{"gufi_dir2index", gufi.ToolQuery, gufi.ToolSQLite3} {
		if _, err := os.Stat(filepath.Join(bin, tool)); err != nil {
			t.Skipf("no %s in %s", tool, bin)
		}
	}
	dir := t.TempDir()
	ix := filepath.Join(dir, "ix")
	os.MkdirAll(ix, 0o755)
	sqlite := func(db, sql string) {
		t.Helper()
		if out, err := exec.Command(filepath.Join(bin, gufi.ToolSQLite3), db, sql).CombinedOutput(); err != nil {
			t.Fatalf("%s: %v %s", db, err, out)
		}
	}
	// Thirty folders under the top, each with a folder three deep: the
	// sample (twelve databases, breadth first) reaches the top and the first
	// eleven. Only the last folder's deepest has vectors, and one other its
	// words, as a library of code with a few documents would.
	const gvec = "CREATE TABLE gvec (cid INTEGER PRIMARY KEY, fp384 BLOB); CREATE TABLE gvecmodel (model TEXT);"
	const words = "CREATE TABLE words (tinode TEXT, fname TEXT, wordf TEXT);"
	index := func(name string, tables [][2]string) string {
		t.Helper()
		src := filepath.Join(dir, "src", name)
		for i := 0; i < 30; i++ {
			f := filepath.Join(src, fmt.Sprintf("a%02d", i), "deep", "x", "y", "f.txt")
			os.MkdirAll(filepath.Dir(f), 0o755)
			os.WriteFile(f, []byte("x"), 0o644)
		}
		indexes := filepath.Join(dir, "indexes")
		os.MkdirAll(indexes, 0o755)
		if out, err := exec.Command(filepath.Join(bin, "gufi_dir2index"), "-x", src, indexes).CombinedOutput(); err != nil {
			t.Fatalf("gufi_dir2index: %v %s", err, out)
		}
		root := filepath.Join(indexes, name)
		for _, tb := range tables {
			sqlite(filepath.Join(root, tb[0], "db.db"), tb[1])
		}
		return root
	}
	few := index("few", [][2]string{{"a29/deep/x/y", gvec}, {"a28/deep/x", words}})
	none := index("none", nil)

	// GUFI through wrappers, whose gufi_query holds the count while hold
	// exists, so what is known before the count answers can be seen.
	wrapped := filepath.Join(dir, "gufi")
	hold := filepath.Join(dir, "hold")
	os.MkdirAll(wrapped, 0o755)
	tools, _ := os.ReadDir(bin)
	for _, tool := range tools {
		wait := ""
		if tool.Name() == gufi.ToolQuery {
			wait = "case \"$*\" in *\"sqlite_master WHERE name = 'words'\"*) while [ -e '" + hold + "' ]; do sleep 0.05; done ;; esac\n"
		}
		os.WriteFile(filepath.Join(wrapped, tool.Name()), []byte("#!/bin/sh\n"+wait+"exec '"+filepath.Join(bin, tool.Name())+"' \"$@\"\n"), 0o755)
	}
	holdCount := func() { os.WriteFile(hold, nil, 0o644) }
	release := func() { os.Remove(hold) }
	t.Cleanup(release)

	local := gufi.NewLocal(wrapped)
	reg := libraries.New(libraries.Options{KBRoot: filepath.Join(dir, "kb"), IndexBase: ix, GufiIndex: filepath.Join(ix, "gufi", "kb"), GufiBin: wrapped,
		Runner: gufi.NewRunner(local, nil, gufi.RunnerOptions{Concurrency: 2, Threads: 2}), Getenv: func(string) string { return "" }})
	ctx := context.Background()
	lib := func(id string) libraries.Library {
		t.Helper()
		l, err := reg.Get(id, "", libraries.Deployment)
		if err != nil {
			t.Fatal(err)
		}
		return l
	}

	// The sample missed both; the count has not answered yet, so neither is
	// known missing, and both are searched.
	holdCount()
	if _, err := reg.Add(ctx, libraries.Def{ID: "few", IndexRoot: few}); err != nil {
		t.Fatal(err)
	}
	if k := reg.Known(few); k == nil || k.Caps.FullText || k.Caps.Vectors || k.ExactAt != "" {
		t.Errorf("before the count: %+v", k)
	}
	if l := lib("few"); reg.Lacks(l, "vectors") || !reg.MeaningSearched(l) || !reg.WordsSearched(l) {
		t.Error("not yet known, and not searched")
	}
	release()
	reg.CountedForTests()
	k := reg.Known(few)
	if k == nil || !k.Caps.FullText || !k.Caps.Vectors || k.Stale || k.ExactAt == "" {
		t.Fatalf("after the count: %+v", k)
	}
	if l := lib("few"); l.Caps != (libraries.Caps{Index: true, FullText: true, Vectors: true}) || !reg.MeaningSearched(l) {
		t.Errorf("few after the count: %+v", l.Caps)
	}
	// Kept on disk with the time it was counted, for the next start.
	var saved map[string]struct {
		Caps    libraries.Caps `json:"caps"`
		ExactAt string         `json:"exactAt"`
	}
	b, _ := os.ReadFile(filepath.Join(ix, "library-caps.json"))
	json.Unmarshal(b, &saved)
	if s := saved[few]; !s.Caps.Vectors || s.ExactAt != k.ExactAt {
		t.Errorf("library-caps.json: %s", b)
	}

	// An index with none is known to have none once counted, and is not
	// searched for them.
	if _, err := reg.Add(ctx, libraries.Def{ID: "none", IndexRoot: none}); err != nil {
		t.Fatal(err)
	}
	reg.CountedForTests()
	l := lib("none")
	if k := reg.Known(none); l.Caps != (libraries.Caps{Index: true}) || k == nil || k.ExactAt == "" {
		t.Errorf("none: %+v %+v", l.Caps, k)
	}
	if !reg.Lacks(l, "vectors") || !reg.Lacks(l, "fullText") || reg.MeaningSearched(l) || reg.WordsSearched(l) {
		t.Error("none is searched for what it is known not to hold")
	}
	// A library the Studio builds at a depth with meaning, seen through the
	// same index, is named as not searched by meaning only once that is known.
	built := l
	built.Meaning, built.Depth, built.Build = "documents", "meaning-documents", &libraries.LocalBuild{State: "ready"}
	if g := reg.Gap(built, true, true); g == nil || !strings.Contains(g.Reason, "not searched by meaning: its index has no vectors yet") {
		t.Errorf("gap: %+v", g)
	}
	// A change marks it stale: not known again, so searched, until counted.
	holdCount()
	reg.StaleProbe(none)
	if reg.Lacks(lib("none"), "vectors") || !reg.MeaningSearched(built) {
		t.Error("a stale count is taken as known")
	}
	stale := built
	stale.Caps = lib("none").Caps
	if g := reg.Gap(stale, true, true); g != nil {
		t.Errorf("a gap while stale: %+v", g)
	}
	release()
	reg.Probe(ctx, none)
	reg.CountedForTests()
	if !reg.Lacks(lib("none"), "vectors") {
		t.Error("counted again, none is still searched for vectors")
	}

	// A count that began before a change is not taken: the tree is counted again.
	sqlite(filepath.Join(none, "a27", "deep", "db.db"), gvec)
	reg.StaleProbe(none)
	reg.Probe(ctx, none)
	reg.CountedForTests()
	if l := lib("none"); !l.Caps.Vectors || reg.Lacks(l, "vectors") {
		t.Errorf("vectors added past the sample: %+v", l.Caps)
	}
}
