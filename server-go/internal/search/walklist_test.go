package search

import (
	"context"
	"database/sql"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/gufi"
	"github.com/parallelworks/activate-studio/server-go/internal/gufitrace"
	"github.com/parallelworks/activate-studio/server-go/internal/index"
	"github.com/parallelworks/activate-studio/server-go/internal/kb"
	"github.com/parallelworks/activate-studio/server-go/internal/libraries"
)

// A search walks only the index folders that hold entries once the folder
// cache knows them all, and finds what the whole walk finds: before the
// cache is filled, after a folder gains an entry or a new folder appears
// (each walked whole until the cache reads it), and on a rolled-up index.
func TestSearchWalksOnlyFoldersWithEntries(t *testing.T) {
	bin := os.Getenv("STUDIO_GUFI_BIN")
	if bin == "" {
		bin = realGufi
	}
	if _, err := os.Stat(filepath.Join(bin, "gufi_dir2index")); err != nil {
		t.Skipf("no gufi_dir2index in %s", bin)
	}
	every := fillEvery
	fillEvery = 0
	t.Cleanup(func() { fillEvery = every })
	dir := t.TempDir()
	kbRoot, ix := filepath.Join(dir, "kb"), filepath.Join(dir, "ix")
	put := func(rel, text string) {
		p := filepath.Join(kbRoot, rel)
		os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	put("t/a.txt", "quokka zebra field notes")
	put("n/zebra.dat", "\x00\x01\x02")
	put("n/deeper/zebra-two.dat", "\x00\x01")
	put("only/sub/b.txt", "zebra crossing notes")
	os.MkdirAll(filepath.Join(kbRoot, "empty", "inner"), 0o755)
	os.MkdirAll(filepath.Join(ix, "gufi"), 0o755)
	if out, err := exec.Command(filepath.Join(bin, "gufi_dir2index"), "-x", kbRoot, filepath.Join(ix, "gufi")).CombinedOutput(); err != nil {
		t.Fatalf("gufi_dir2index: %v %s", err, out)
	}
	root := filepath.Join(ix, "gufi", "kb")
	if _, err := index.WriteWords(t.Context(), index.WordsOptions{KBRoot: kbRoot, Index: root, Cache: filepath.Join(dir, "extract"), Jobs: 1}); err != nil {
		t.Fatal(err)
	}

	engine := func(list bool) (*Engine, []libraries.Library) {
		local := gufi.NewRunner(gufi.NewLocal(bin), nil, gufi.RunnerOptions{})
		getenv := func(string) string { return "" }
		reg := libraries.New(libraries.Options{KBRoot: kbRoot, IndexBase: ix, GufiIndex: root, GufiBin: bin, Getenv: getenv, Runner: local})
		e := &Engine{Reg: reg, GufiBin: bin, GufiIndex: root, KBRoot: kbRoot, IndexBase: ix, Getenv: getenv, Local: local,
			Tags: &kb.Tags{Roots: kb.Roots{GufiIndex: root}, Runner: local}}
		if !list {
			e.walkLists.unlisted = map[string]time.Time{root: time.Now()}
		}
		libs, _, err := reg.Scope([]string{"kb"}, libraries.ViewerOf(""), "kb")
		if err != nil || len(libs) != 1 {
			t.Fatalf("scope: %v %v", libs, err)
		}
		return e, libs
	}
	e, libs := engine(true)
	// run gives the searches' answers and, for each search, whether its walk
	// went over a path list.
	run := func(e *Engine, libs []libraries.Library) (answer string, listed []bool) {
		var out []any
		for _, q := range []string{"zebra", "quokka", "notes", "inner", "late"} {
			ctx, done := gufitrace.Start(context.Background(), "search")
			out = append(out, e.SearchScope(ctx, libs, q, 20, ScopeOpts{Omitted: &libraries.Omissions{}}))
			list := false
			for _, c := range done() {
				if c.Failed != "" || (c.Stderr != nil && *c.Stderr != "") {
					t.Errorf("%s: failed %q, stderr %v", c.Command, c.Failed, c.Stderr)
				}
				if strings.Contains(c.Command, "--path-list /dev/stdin") {
					list = true
					if strings.Contains(c.Command, "WHERE EXISTS") {
						t.Errorf("a walk over a path list keeps the files gate: %s", c.Command)
					}
				}
			}
			listed = append(listed, list)
		}
		e.walkLists.bg.Wait()
		b, _ := json.Marshal(out)
		return string(b), listed
	}
	// The first search after a change walks the whole tree and reads the
	// changed folders behind it, so later ones may already be listed.
	const (
		whole      = "whole"
		wholeFirst = "whole first"
		listedAll  = "listed"
	)
	check := func(step, want string) string {
		t.Helper()
		got, listed := run(e, libs)
		fresh, flibs := engine(false)
		ref, _ := run(fresh, flibs)
		if got != ref {
			t.Errorf("%s:\n got %s\nwant %s", step, got, ref)
		}
		ok := true
		switch want {
		case whole:
			ok = !slices.Contains(listed, true)
		case wholeFirst:
			ok = !listed[0]
		case listedAll:
			ok = !slices.Contains(listed, false)
		}
		if !ok {
			t.Errorf("%s: walks over a path list %v, want %s", step, listed, want)
		}
		return got
	}

	check("first search, cache empty", wholeFirst)
	got := check("cache filled", listedAll)
	for _, f := range []string{"a.txt", "zebra.dat", "zebra-two.dat", "b.txt"} {
		if !strings.Contains(got, f) {
			t.Errorf("%s not found: %s", f, got)
		}
	}
	dirs, fill, ok := e.Tags.FoldersWithEntries(root)
	var rels []string
	for _, d := range dirs {
		r, _ := filepath.Rel(root, d)
		rels = append(rels, r)
	}
	if !ok || fill || !slices.Equal(rels, []string{"n", "n/deeper", "only/sub", "t"}) {
		t.Fatalf("folders with entries %v (fill %v, ok %v), want n, n/deeper, only/sub, t", rels, fill, ok)
	}

	// An empty folder gains an entry: walked whole at once, then listed.
	h, err := sql.Open("sqlite", filepath.Join(root, "empty", "inner", "db.db"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.Exec("ATTACH ? AS o; INSERT INTO entries SELECT * FROM o.entries WHERE name = 'zebra.dat'; UPDATE entries SET name = 'zebra-late.dat'; DETACH o;",
		filepath.Join(root, "n", "db.db")); err != nil {
		t.Fatal(err)
	}
	h.Close()
	if got := check("an empty folder gains an entry", wholeFirst); !strings.Contains(got, "zebra-late.dat") {
		t.Errorf("the new entry is not found: %s", got)
	}
	check("after it is read", listedAll)

	// A new index folder: walked whole at once, then listed.
	b, err := os.ReadFile(filepath.Join(root, "n", "deeper", "db.db"))
	if err != nil {
		t.Fatal(err)
	}
	os.MkdirAll(filepath.Join(root, "n", "fresh"), 0o755)
	if err := os.WriteFile(filepath.Join(root, "n", "fresh", "db.db"), b, 0o644); err != nil {
		t.Fatal(err)
	}
	if got := check("a new folder", wholeFirst); !strings.Contains(got, "n/fresh/zebra-two.dat") {
		t.Errorf("the new folder's entry is not found: %s", got)
	}
	check("after it is read", listedAll)

	if _, err := os.Stat(filepath.Join(bin, "gufi_rollup")); err != nil {
		t.Logf("no gufi_rollup in %s", bin)
		return
	}
	if out, err := exec.Command(filepath.Join(bin, "gufi_rollup"), root).CombinedOutput(); err != nil {
		t.Fatalf("gufi_rollup: %v %s", err, out)
	}
	check("rolled up", whole)
	check("rolled up, again", whole)
}
