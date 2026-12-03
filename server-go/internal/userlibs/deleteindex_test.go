package userlibs

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/libraries"
)

// runDelete runs indexDeleteSh as a build's owner would, with home.
func runDelete(t *testing.T, home, idx, src string) string {
	t.Helper()
	cmd := exec.Command("sh", "-c", indexDeleteSh, "_", idx, src)
	cmd.Env = append(os.Environ(), "HOME="+home)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	return strings.TrimSpace(string(out))
}

func touch(t *testing.T, p string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
}

// builtIndex lays out what a build writes in idx for the folder src.
func builtIndex(t *testing.T, idx, src string) {
	touch(t, filepath.Join(src, "paper.pdf"))
	touch(t, filepath.Join(idx, filepath.Base(src), "db.db"))
	touch(t, filepath.Join(idx, filepath.Base(src), "sub", "db.db"))
	touch(t, filepath.Join(idx, ".studio-index.json"))
	touch(t, filepath.Join(idx, ".extract", "a"))
	touch(t, filepath.Join(idx, ".embed-cache.db"))
}

func TestIndexDeleteDeletesWhatTheBuildWrote(t *testing.T) {
	home := t.TempDir()
	src := filepath.Join(home, "papers")
	idx := filepath.Join(home, "indexes", "papers")
	builtIndex(t, idx, src)
	if got := runDelete(t, home, idx, src); got != "deleted" {
		t.Fatalf("got %q", got)
	}
	if _, err := os.Stat(idx); !os.IsNotExist(err) {
		t.Fatal("the index folder is still there")
	}
	if _, err := os.Stat(filepath.Join(src, "paper.pdf")); err != nil {
		t.Fatal("the indexed folder was touched")
	}
	if got := runDelete(t, home, idx, src); got != "gone" {
		t.Fatalf("again: got %q", got)
	}
}

func TestIndexDeleteKeepsOtherFiles(t *testing.T) {
	home := t.TempDir()
	src := filepath.Join(home, "papers")
	idx := filepath.Join(home, "idx")
	builtIndex(t, idx, src)
	touch(t, filepath.Join(idx, "notes.txt"))
	if got := runDelete(t, home, idx, src); got != "kept" {
		t.Fatalf("got %q", got)
	}
	if _, err := os.Stat(filepath.Join(idx, "notes.txt")); err != nil {
		t.Fatal("a file the build did not write was deleted")
	}
	if _, err := os.Stat(filepath.Join(idx, "papers")); !os.IsNotExist(err) {
		t.Fatal("the index tree is still there")
	}
}

func TestIndexDeleteRefuses(t *testing.T) {
	home := t.TempDir()
	src := filepath.Join(home, "papers")
	builtIndex(t, filepath.Join(src, "inside"), src)
	for _, c := range []struct{ idx, src, want string }{
		{home, filepath.Join(t.TempDir(), "x"), "refused"},
		{src, src, "refused"},
		{filepath.Join(src, "inside"), src, "refused"},
		{home + "/.", filepath.Join(home, "elsewhere"), "refused"},
	} {
		if got := runDelete(t, home, c.idx, c.src); got != c.want {
			t.Errorf("%s for %s: got %q, want %q", c.idx, c.src, got, c.want)
		}
	}
	// A folder around the indexed one.
	outer := filepath.Join(t.TempDir(), "outer")
	touch(t, filepath.Join(outer, ".studio-index.json"))
	touch(t, filepath.Join(outer, "data", "f"))
	if got := runDelete(t, home, outer, filepath.Join(outer, "data")); got != "refused" {
		t.Errorf("around the folder: got %q", got)
	}
	// No record of a build, outside the Studio's own folder.
	other := filepath.Join(home, "other")
	touch(t, filepath.Join(other, "tree", "db.db"))
	if got := runDelete(t, home, other, src); got != "foreign" {
		t.Errorf("foreign: got %q", got)
	}
	if _, err := os.Stat(filepath.Join(other, "tree", "db.db")); err != nil {
		t.Fatal("a folder with no record of a build was touched")
	}
	// The Studio's default folder holds a first build that never finished.
	first := filepath.Join(home, ".activate-studio", "indexes", "papers-1234")
	touch(t, filepath.Join(first, ".build", "papers", "db.db"))
	if got := runDelete(t, home, first, src); got != "deleted" {
		t.Errorf("default folder: got %q", got)
	}
}

func TestIndexFolder(t *testing.T) {
	yes := true
	root := "/home/ann/.activate-studio/indexes/papers-1/papers"
	for _, c := range []struct {
		d    libraries.UserDef
		want string
	}{
		{libraries.UserDef{Build: &libraries.RemoteBuild{IndexDir: "/scratch/idx"}}, "/scratch/idx"},
		{libraries.UserDef{IndexRoot: &root}, "/home/ann/.activate-studio/indexes/papers-1"},
		{libraries.UserDef{IndexRoot: &root, Existing: &yes}, ""},
		{libraries.UserDef{IndexRoot: &root, Transport: "ssh"}, ""},
		{libraries.UserDef{}, ""},
	} {
		if got := IndexFolder(&c.d); got != c.want {
			t.Errorf("IndexFolder = %q, want %q", got, c.want)
		}
	}
}
