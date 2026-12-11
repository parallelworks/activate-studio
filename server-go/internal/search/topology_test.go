package search

import (
	"database/sql"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/gufi"
)

// topologyIndex is a GUFI index of a tree deeper than TopologyLevels, with
// folder names that sort around '/' (a space, a dash, an accent, a capital)
// and an empty folder.
func topologyIndex(t *testing.T) (bin, root string) {
	t.Helper()
	bin = os.Getenv("STUDIO_GUFI_BIN")
	if bin == "" {
		bin = "/opt/gufi/bin"
	}
	for _, tool := range []string{"gufi_dir2index", gufi.ToolQuery} {
		if _, err := os.Stat(filepath.Join(bin, tool)); err != nil {
			t.Skipf("no %s in %s", tool, bin)
		}
	}
	base := t.TempDir()
	src := filepath.Join(base, "src")
	files := map[string]int{
		"top.txt": 5, "a/one.txt": 10, "a/b/c/d/e/f/six.txt": 60, "a/b/c/d/e/f/g/seven.txt": 70,
		"a/b/c/d/e/f/g/h/eight.txt": 80, "a b/sp.txt": 20, "a-b/dash.txt": 30, "a/z/last.txt": 40,
		"café/menu.txt": 50, "Z/upper.txt": 15,
	}
	if err := os.MkdirAll(filepath.Join(src, "empty"), 0o755); err != nil {
		t.Fatal(err)
	}
	for f, n := range files {
		p := filepath.Join(src, f)
		os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, make([]byte, n), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	ix := filepath.Join(base, "ix")
	os.MkdirAll(ix, 0o755)
	if out, err := exec.Command(filepath.Join(bin, "gufi_dir2index"), "-x", src, ix).CombinedOutput(); err != nil {
		t.Fatalf("gufi_dir2index: %v %s", err, out)
	}
	return bin, filepath.Join(ix, "src")
}

// topologies are Topology(dir) read from the index's folders and by a walk.
func topologies(t *testing.T, folders, walker *Engine, dir string) (got, walk Topology) {
	t.Helper()
	walk, werr := walker.Topology(t.Context(), nil, dir, true)
	got, err := folders.Topology(t.Context(), nil, dir, true)
	if (err == nil) != (werr == nil) {
		t.Fatalf("%q: by folder %v, by walk %v", dir, err, werr)
	}
	got.MS, walk.MS = nil, nil
	return got, walk
}

func TestTopologyFromFoldersMatchesTheWalk(t *testing.T) {
	bin, root := topologyIndex(t)
	e, runner := countsEngine(bin, root)
	walker, _ := countsEngine(bin, root)
	walker.Tags = nil
	whole, _ := topologies(t, e, walker, "")
	if !slices.ContainsFunc(*whole.Dirs, func(r TopologyRow) bool { return r.Dir == "a/b/c/d/e/f" && r.Files == 3 && r.Bytes == 210 }) {
		t.Fatalf("no row cut at %d levels: %+v", TopologyLevels, *whole.Dirs)
	}
	for _, dir := range []string{"", "a", "a/b/c", "a/b/c/d/e/f/g", "a b", "empty", "missing"} {
		before := runner.Stats().Runs
		got, walk := topologies(t, e, walker, dir)
		if n := runner.Stats().Runs - before; dir != "missing" && n != 0 {
			t.Errorf("%q: %d walks, want 0 (read folder by folder)", dir, n)
		}
		if !reflect.DeepEqual(got, walk) {
			t.Errorf("%q:\nby folder %+v %+v\nby walk   %+v %+v", dir, got, got.Dirs, walk, walk.Dirs)
		}
	}
}

func TestTopologyFromFoldersSeesAFolderChange(t *testing.T) {
	bin, root := topologyIndex(t)
	e, _ := countsEngine(bin, root)
	walker, _ := countsEngine(bin, root)
	walker.Tags = nil
	topologies(t, e, walker, "")
	db, err := sql.Open("sqlite", filepath.Join(root, "a", "db.db"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("UPDATE summary SET totfiles = totfiles + 5, totsize = totsize + 500"); err != nil {
		t.Fatal(err)
	}
	db.Close()
	got, walk := topologies(t, e, walker, "")
	if !reflect.DeepEqual(got, walk) {
		t.Errorf("after a change:\nby folder %+v\nby walk   %+v", *got.Dirs, *walk.Dirs)
	}
	if !slices.Contains(*got.Dirs, TopologyRow{Dir: "a", Files: 6, Bytes: 510}) {
		t.Errorf("the change is not in %+v", *got.Dirs)
	}
}

func TestTopologyOfARolledUpIndexIsTheWalk(t *testing.T) {
	bin, root := topologyIndex(t)
	if _, err := os.Stat(filepath.Join(bin, "gufi_rollup")); err != nil {
		t.Skipf("no gufi_rollup in %s", bin)
	}
	if out, err := exec.Command(filepath.Join(bin, "gufi_rollup"), root).CombinedOutput(); err != nil {
		t.Fatalf("gufi_rollup: %v %s", err, out)
	}
	e, runner := countsEngine(bin, root)
	walker, _ := countsEngine(bin, root)
	walker.Tags = nil
	before := runner.Stats().Runs
	got, walk := topologies(t, e, walker, "")
	if n := runner.Stats().Runs - before; n != 1 {
		t.Errorf("%d walks, want 1 (a rolled-up index is walked)", n)
	}
	if !reflect.DeepEqual(got, walk) {
		t.Errorf("rolled up:\nby folder %+v\nby walk   %+v", *got.Dirs, *walk.Dirs)
	}
}
