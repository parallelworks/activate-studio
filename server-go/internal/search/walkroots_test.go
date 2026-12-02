package search

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/gufi"
)

// walkIndex is a GUFI index of a folder named name holding files.
func walkIndex(t *testing.T, bin, name string, files []string) string {
	t.Helper()
	base := t.TempDir()
	src := filepath.Join(base, name)
	for _, f := range files {
		p := filepath.Join(src, f)
		os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	ix := filepath.Join(base, "ix")
	os.MkdirAll(ix, 0o755)
	if out, err := exec.Command(filepath.Join(bin, "gufi_dir2index"), "-x", src, ix).CombinedOutput(); err != nil {
		t.Fatalf("gufi_dir2index: %v %s", err, out)
	}
	return filepath.Join(ix, name)
}

func walkGufi(t *testing.T) string {
	t.Helper()
	bin := os.Getenv("STUDIO_GUFI_BIN")
	if bin == "" {
		bin = realGufi
	}
	for _, tool := range []string{"gufi_dir2index", gufi.ToolQuery} {
		if _, err := os.Stat(filepath.Join(bin, tool)); err != nil {
			t.Skipf("no %s in %s", tool, bin)
		}
	}
	return bin
}

var namesAndPaths = gufi.WalkLimits{Names: 10, Paths: 10, Words: 30, WordsPerDir: 10, VectorsPerDir: 3}

func rowsOf(rows []gufi.WalkRow, kind string) []string {
	var out []string
	for _, r := range rows {
		if r.Kind == kind {
			out = append(out, r.Path)
		}
	}
	return out
}

// Folder paths are matched below the root, whatever the root's own path
// holds: spaces, quotes, characters outside the basic plane.
func TestFolderPathsBelowARootWithAnyName(t *testing.T) {
	bin := walkGufi(t)
	root := walkIndex(t, bin, "lib it's \U0001F4C1 two", []string{"harbor/one.md", "other/two.md"})
	e, _ := countsEngine(bin, root)
	rows, err := e.WalkSearch(t.Context(), "harbor", namesAndPaths, []string{root}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := rowsOf(rows, "path"); !slices.Equal(got, []string{"harbor/one.md"}) {
		t.Errorf("harbor: %q", got)
	}
	noNames := namesAndPaths
	noNames.Names = 0
	rows, err = e.WalkSearch(t.Context(), "two", noNames, []string{root}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := rowsOf(rows, "path"); len(got) != 0 {
		t.Errorf("the root's own name is taken for a folder below it: %q", got)
	}
}

// Several roots go in one walk, and each row goes back to its own root.
func TestSeveralRootsInOneWalk(t *testing.T) {
	bin := walkGufi(t)
	a := walkIndex(t, bin, "one", []string{"shared-name.md", "x/only-one.md"})
	b := walkIndex(t, bin, "two", []string{"shared-name.md", "y/only-two.md"})
	e, runner := countsEngine(bin, a)
	before := runner.Stats().Runs
	rows, err := e.WalkSearch(t.Context(), "shared", namesAndPaths, []string{a, b}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if n := runner.Stats().Runs - before; n != 1 {
		t.Errorf("%d walks", n)
	}
	var got []string
	for _, r := range rows {
		if r.Kind == "name" {
			got = append(got, filepath.Base(r.Root)+" "+r.Path)
		}
	}
	slices.Sort(got)
	if !slices.Equal(got, []string{"one shared-name.md", "two shared-name.md"}) {
		t.Errorf("names %q", got)
	}
}
