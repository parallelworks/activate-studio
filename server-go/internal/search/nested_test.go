package search

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"sort"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/gufitrace"
	"github.com/parallelworks/activate-studio/server-go/internal/libraries"
)

// nestedOnCluster is vtEngine with a third library of the person's on the
// cluster, of a folder inside u-proj's (proj/runs), both with the folder
// they index there.
func nestedOnCluster(t *testing.T) *Engine {
	t.Helper()
	e := vtEngine(t)
	dir := filepath.Dir(e.IndexBase)
	idx := filepath.Join(dir, "cluster", "idx-runs")
	os.MkdirAll(idx, 0o755)
	if out, err := exec.Command(filepath.Join(realGufi, "gufi_dir2index"), "-x", filepath.Join(dir, "cluster", "proj", "runs"), idx).CombinedOutput(); err != nil {
		t.Fatalf("%s %v", out, err)
	}
	h := sha256.Sum256([]byte("single"))
	ud := filepath.Join(e.IndexBase, "users", hex.EncodeToString(h[:])[:16])
	def := func(id, root, src string) map[string]any {
		return map[string]any{"id": id, "label": id, "site": "cluster-a", "resource": "pw://jdoe/cluster-a", "sourceDir": src, "sourceRoot": src,
			"indexRoot": root, "gufiBin": realGufi, "state": "ready", "run": nil, "error": nil, "builtAt": nil, "directories": 1, "files": 1, "scheduler": nil}
	}
	b, _ := json.Marshal([]any{
		def("u-proj", filepath.Join(dir, "cluster", "idx", "proj"), "/home/jdoe/proj"),
		def("u-runs", filepath.Join(idx, "runs"), "/home/jdoe/proj/runs"),
	})
	if err := os.WriteFile(filepath.Join(ud, "libraries.json"), b, 0o644); err != nil {
		t.Fatal(err)
	}
	return e
}

// Two of a person's libraries on one system, one inside the other's
// folder: a search and a list of files across them give a file both
// hold once, the inner library's, by either engine; totals by type say
// they count it twice.
func TestNestedLibrariesOnOneSystem(t *testing.T) {
	e := nestedOnCluster(t)
	single := libraries.ViewerOf("")
	libs, _, err := e.Reg.Scope(context.Background(), []string{"all"}, single, "kb")
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, l := range libs {
		ids = append(ids, l.ID)
	}
	if !reflect.DeepEqual(ids, []string{"kb", "u-proj", "u-runs"}) {
		t.Fatalf("libraries %v", ids)
	}
	pick := func(hs []ScopedHit) []string {
		var out []string
		for _, h := range hs {
			out = append(out, h.Library.ID+":"+h.Path)
		}
		sort.Strings(out)
		return out
	}
	engine := "parallel"
	e.SearchEngine = func() string { return engine }
	search := func(q string, libs []libraries.Library) ([]string, bool) {
		ctx, done := gufitrace.Start(context.Background(), "search")
		hits := e.SearchScope(ctx, libs, q, 20, ScopeOpts{Omitted: &libraries.Omissions{}})
		vt := false
		for _, c := range done() {
			vt = vt || c.Engine == "gufi_vt"
		}
		return pick(hits), vt
	}
	for _, eng := range []string{"parallel", "gufi_vt"} {
		engine = eng
		got, vt := search("log", libs)
		if vt != (eng == "gufi_vt") {
			t.Fatalf("%s: gufi_vt ran %v", eng, vt)
		}
		if !reflect.DeepEqual(got, []string{"u-runs:log.txt"}) {
			t.Fatalf("%s across all: %v", eng, got)
		}
		if got, _ := search("log", libs[1:2]); !reflect.DeepEqual(got, []string{"u-proj:runs/log.txt"}) {
			t.Fatalf("%s, u-proj alone: %v", eng, got)
		}
		if got, _ := search("tiny", libs); !reflect.DeepEqual(got, []string{"u-proj:tiny.txt"}) {
			t.Fatalf("%s, outside the inner folder: %v", eng, got)
		}
	}

	rows := func(body string) (*QueryResult, []string) {
		t.Helper()
		r, err := e.QueryScope(context.Background(), []byte(body), single, "kb")
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for i, row := range r.Rows {
			out = append(out, r.RowLibraries[i]+":"+row[1])
		}
		return r, out
	}
	for _, vt := range []bool{true, false} {
		run := func(fn func()) {
			if vt {
				fn()
			} else {
				vtOff(t, fn)
			}
		}
		run(func() {
			r, got := rows(`{"canned":"largest","n":3,"library":"all"}`)
			if vt && r.Engine != "gufi_vt" {
				t.Fatalf("engine %q: %s", r.Engine, r.MergeReason)
			}
			if !reflect.DeepEqual(got, []string{"u-proj:huge.bin", "kb:a/big.bin", "u-runs:log.txt"}) || r.Nested != "" {
				t.Fatalf("largest (gufi_vt %v): %v %q", vt, got, r.Nested)
			}
			g, _ := rows(`{"canned":"by_extension","n":10,"library":"all"}`)
			if g.Nested != "u-runs is inside u-proj: files there are counted in both." {
				t.Fatalf("by type (gufi_vt %v): %q rows %v libs %v failed %+v", vt, g.Nested, g.Rows, g.RowLibraries, g.Failed)
			}
		})
	}
}
