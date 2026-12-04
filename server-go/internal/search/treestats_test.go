package search

import (
	"database/sql"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/gufi"
	"github.com/parallelworks/activate-studio/server-go/internal/kb"
)

// countsIndex is a GUFI index of a tree with names of every shape the
// counts group by type (case, no dot, a trailing dot, two dots, a dotfile),
// types tied on bytes and count, and labels on folders and files.
func countsIndex(t *testing.T) (bin, root string) {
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
		"top.PDF": 300, "notes": 7, "a/report.pdf": 1200, "a/data.tar.gz": 40, "a/.hidden": 3, "a/b/trailing.": 9,
		"a/b/x.txt": 10, "a/b/y.TXT": 11, "a/b/c/deep.md": 40, "a/b/c/z.pdf": 1200, "e/one.txt": 10,
	}
	if err := os.MkdirAll(filepath.Join(src, "empty"), 0o755); err != nil {
		t.Fatal(err)
	}
	for f, n := range files {
		p := filepath.Join(src, f)
		os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, []byte(strings.Repeat("x", n)), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	ix := filepath.Join(base, "ix")
	os.MkdirAll(ix, 0o755)
	if out, err := exec.Command(filepath.Join(bin, "gufi_dir2index"), "-x", src, ix).CombinedOutput(); err != nil {
		t.Fatalf("gufi_dir2index: %v %s", err, out)
	}
	root = filepath.Join(ix, "src")
	labelRow(t, root, "", "src", true, "everything")
	labelRow(t, root, "a", "a", true, " alpha, beta ,")
	labelRow(t, root, "a/b", "x.txt", false, "gamma")
	labelRow(t, root, "a/b", "y.TXT", false, "gamma")
	labelRow(t, root, "a/b/c", "z.pdf", false, "beta,delta")
	labelRow(t, root, "e", "one.txt", false, "")
	return bin, root
}

func labelRow(t *testing.T, root, rel, name string, dir bool, tags string) {
	t.Helper()
	db, err := sql.Open("sqlite", filepath.Join(root, rel, "db.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	table := "entries"
	if dir {
		table = "summary"
	}
	var inode string
	if err := db.QueryRow("SELECT CAST(inode AS TEXT) FROM "+table+" WHERE name = ?", name).Scan(&inode); err != nil {
		t.Fatalf("%s/%s: %v", rel, name, err)
	}
	if _, err := db.Exec("INSERT INTO xattrs_pwd VALUES (?, ?, ?)", inode, kb.TagXattr, tags); err != nil {
		t.Fatal(err)
	}
}

func countsEngine(bin, root string) (*Engine, *gufi.Runner) {
	r := gufi.NewRunner(gufi.NewLocal(bin), nil, gufi.RunnerOptions{})
	return &Engine{Local: r, GufiBin: bin, GufiIndex: root, Tags: &kb.Tags{Roots: kb.Roots{GufiIndex: root}},
		Getenv: func(string) string { return "" }}, r
}

func TestTreeStatsFromFoldersMatchTheWalk(t *testing.T) {
	bin, root := countsIndex(t)
	e, runner := countsEngine(bin, root)
	whole, err := e.treeStatsWalk(t.Context(), root, "")
	if err != nil {
		t.Fatal(err)
	}
	if whole.Files != 11 || whole.Dirs != 6 || len(whole.Labels) != 5 {
		t.Fatalf("the walk counted %+v", whole)
	}
	for _, sub := range []string{"", "a", "a/b", "a/b/c", "empty", "e"} {
		walk, err := e.treeStatsWalk(t.Context(), root, sub)
		if err != nil {
			t.Fatal(err)
		}
		before := runner.Stats().Runs
		got, err := e.treeStatsNow(t.Context(), root, sub)
		if err != nil {
			t.Fatal(err)
		}
		if n := runner.Stats().Runs - before; n != 0 {
			t.Errorf("%q: %d walks, want 0 (read folder by folder)", sub, n)
		}
		if !reflect.DeepEqual(got, walk) {
			t.Errorf("%q:\nby folder %+v\nby walk   %+v", sub, got, walk)
		}
	}
}

func TestTreeStatsSeeAFolderChange(t *testing.T) {
	bin, root := countsIndex(t)
	e, _ := countsEngine(bin, root)
	if _, err := e.treeStatsNow(t.Context(), root, ""); err != nil {
		t.Fatal(err)
	}
	labelRow(t, root, "a/b", "trailing.", false, "late")
	got, err := e.treeStatsNow(t.Context(), root, "")
	if err != nil {
		t.Fatal(err)
	}
	walk, err := e.treeStatsWalk(t.Context(), root, "")
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, walk) {
		t.Errorf("after a change:\nby folder %+v\nby walk   %+v", got, walk)
	}
	if !reflect.DeepEqual(got.Labels[len(got.Labels)-1], LabelCount{"late", 1}) {
		t.Errorf("labels after the change %+v", got.Labels)
	}
}

func TestTreeStatsOnARolledUpIndexAreTheWalk(t *testing.T) {
	bin, root := countsIndex(t)
	if _, err := os.Stat(filepath.Join(bin, "gufi_rollup")); err != nil {
		t.Skipf("no gufi_rollup in %s", bin)
	}
	if out, err := exec.Command(filepath.Join(bin, "gufi_rollup"), root).CombinedOutput(); err != nil {
		t.Fatalf("gufi_rollup: %v %s", err, out)
	}
	e, runner := countsEngine(bin, root)
	walk, err := e.treeStatsWalk(t.Context(), root, "")
	if err != nil {
		t.Fatal(err)
	}
	before := runner.Stats().Runs
	got, err := e.treeStatsNow(t.Context(), root, "")
	if err != nil {
		t.Fatal(err)
	}
	if n := runner.Stats().Runs - before; n != 2 {
		t.Errorf("%d walks, want 2 (a rolled-up index is walked)", n)
	}
	if !reflect.DeepEqual(got, walk) {
		t.Errorf("rolled up:\nnow  %+v\nwalk %+v", got, walk)
	}
}

func TestTreeStatsThroughASymlinkedIndex(t *testing.T) {
	bin, root := countsIndex(t)
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(root, link); err != nil {
		t.Fatal(err)
	}
	e, _ := countsEngine(bin, link)
	walk, err := e.treeStatsWalk(t.Context(), link, "")
	if err != nil {
		t.Fatal(err)
	}
	if walk.Files != 11 {
		t.Fatalf("the walk through the link counted %+v", walk)
	}
	got, err := e.treeStatsNow(t.Context(), link, "")
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, walk) {
		t.Errorf("through a link:\nnow  %+v\nwalk %+v", got, walk)
	}
}
