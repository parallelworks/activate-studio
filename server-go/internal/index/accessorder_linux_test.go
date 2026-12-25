package index

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// passed opens the test's own folders, as a system's are.
func passed(dir string) {
	for d := dir; strings.HasPrefix(d, filepath.Clean(os.TempDir())+"/"); d = filepath.Dir(d) {
		if os.Chmod(d, 0o755) != nil {
			break
		}
	}
}

// withAccess is a Studio whose index has its folders' permissions, of the
// modes given.
func withAccess(t *testing.T, modes map[string]os.FileMode) *fixture {
	t.Helper()
	f := newSignedIn(t)
	passed(filepath.Dir(f.kb))
	for p := range modes {
		if err := os.MkdirAll(filepath.Join(f.kb, p), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for p, m := range modes {
		if err := os.Chmod(filepath.Join(f.kb, p), m); err != nil {
			t.Fatal(err)
		}
	}
	passed(filepath.Dir(f.ix.P.GufiIndex))
	f.build()
	f.setAccess(true, "")
	return f
}

// job runs run as a job of the index and waits for it.
func (f *fixture) job(run func(c *jobCtx) error) error {
	f.t.Helper()
	rec, err := f.ix.enqueue("folder", "", "test", run, "")
	if err != nil {
		f.t.Fatal(err)
	}
	_, err = rec.wait(context.Background())
	return err
}

// A folder indexed alone opens once those in it have their own source's
// permissions too.
func TestAFolderIndexedAloneOpensAfterThoseInIt(t *testing.T) {
	f := withAccess(t, map[string]os.FileMode{"": 0o755, "alpha": 0o700, "alpha/secret": 0o755})
	tree := f.ix.P.GufiIndex
	os.Chmod(filepath.Join(f.kb, "alpha", "secret"), 0o700)
	os.Chmod(filepath.Join(f.kb, "alpha"), 0o755)
	if err := f.job(func(c *jobCtx) error { return c.indexAlone("alpha") }); err != nil {
		t.Fatal(err)
	}
	if got := access(t, filepath.Join(tree, "alpha")); got != "group::r-x other::r-x" {
		t.Errorf("alpha: %s", got)
	}
	for _, p := range []string{"alpha/secret", "alpha/secret/db.db"} {
		if got := access(t, filepath.Join(tree, p)); got != closed {
			t.Errorf("%s, closed at its source, with alpha open: %s", p, got)
		}
	}
}

// A pass that could not go over the index closes it, and the files at the
// top indexed again after, in the same sync, do not open it.
func TestAnIndexClosedByAFailedPassStaysClosed(t *testing.T) {
	f := withAccess(t, map[string]os.FileMode{"": 0o755, "alpha": 0o755})
	tree, ctx := f.ix.P.GufiIndex, context.Background()
	os.Chmod(filepath.Join(f.kb, "alpha"), 0o700)
	os.Rename(f.kb, f.kb+".away")
	f.ix.mirrorAll(ctx, func(string) {})
	os.Rename(f.kb+".away", f.kb)
	if f.ix.accessAnswer().Failed == "" || access(t, tree) != closed {
		t.Fatalf("the pass did not fail: %s", access(t, tree))
	}
	for _, rel := range []string{"", "beta"} {
		if err := f.job(func(c *jobCtx) error { return c.indexAlone(rel) }); err != nil {
			t.Fatal(err)
		}
		if got := access(t, tree); got != closed || f.ix.accessAnswer().Failed == "" {
			t.Errorf("after %q was indexed alone: the top %s, failed %q", rel, got, f.ix.accessAnswer().Failed)
		}
	}
	f.ix.Sweep(ctx, func(string) {})
	if got := access(t, tree) + ", " + access(t, filepath.Join(tree, "alpha")); got != "group::r-x other::r-x, "+closed || f.ix.accessAnswer().Failed != "" {
		t.Errorf("after a whole pass, the top and alpha: %s", got)
	}
}

// A source folder with as long an access list as the file system takes: the
// index is built and kept in step, with that folder closed and counted.
func TestAnIndexOfAFolderWithAFullList(t *testing.T) {
	f := withAccess(t, map[string]os.FileMode{"": 0o755, "alpha": 0o755})
	spec := strings.Builder{}
	spec.WriteString("g::---\no::---\nm::r-x\n")
	for i := range 503 {
		fmt.Fprintf(&spec, "u:%d:r-x\n", 60000+i)
	}
	set := exec.Command("setfacl", "-M", "-", filepath.Join(f.kb, "beta", "inner"))
	set.Stdin = strings.NewReader(spec.String())
	if b, err := set.CombinedOutput(); err != nil {
		t.Skipf("this file system does not take the list: %s", b)
	}
	tree := f.ix.P.GufiIndex
	check := func(when string) {
		t.Helper()
		rep := f.ix.accessAnswer().Report
		if f.ix.accessAnswer().Failed != "" || rep == nil || rep.Closed != 1 || strings.Join(rep.Examples, " ") != "beta/inner" {
			t.Errorf("%s: %+v, failed %q", when, rep, f.ix.accessAnswer().Failed)
		}
		if got := access(t, filepath.Join(tree, "beta", "inner")); got != closed {
			t.Errorf("%s: the folder is %s", when, got)
		}
		if got := access(t, tree) + ", " + access(t, filepath.Join(tree, "beta")); got != "group::r-x other::r-x, group::r-x other::r-x" {
			t.Errorf("%s: the top and beta: %s", when, got)
		}
	}
	f.ix.Sweep(context.Background(), func(string) {})
	check("a sync")
	f.build()
	check("a build")
}

// swapped puts an open folder of other files in place of the private
// beta/inner, as anyone who can write in beta can.
func (f *fixture) swapped() {
	f.t.Helper()
	inner := filepath.Join(f.kb, "beta", "inner")
	if err := os.Rename(inner, filepath.Join(f.kb, "beta", "kept")); err != nil {
		f.t.Error(err)
	}
	write(f.t, filepath.Join(inner, "other.md"), "an open folder\n")
	os.Chmod(inner, 0o755)
}

// A folder replaced after GUFI read it, by one open to everyone: its names
// are the private folder's, so it stays closed until it is read again.
func TestAFolderReplacedAfterItWasRead(t *testing.T) {
	for _, whole := range []bool{false, true} {
		f := withAccess(t, map[string]os.FileMode{"": 0o755, "beta": 0o755, "beta/inner": 0o700})
		write(t, filepath.Join(f.kb, "beta", "inner", "deep", "x.md"), "x\n")
		os.Chmod(filepath.Join(f.kb, "beta", "inner", "deep"), 0o755)
		// Held as it reads the text: GUFI is done by then.
		f.ix.holdFile = filepath.Join(filepath.Dir(f.kb), "hold")
		write(t, f.ix.holdFile, "")
		done := make(chan error, 1)
		go func() {
			done <- f.job(func(c *jobCtx) error {
				if whole {
					return c.buildWholeFolder()
				}
				return c.indexSubtree("beta")
			})
		}()
		for range 400 {
			if f.inText() {
				break
			}
			time.Sleep(10 * time.Millisecond)
		}
		f.swapped()
		os.Remove(f.ix.holdFile)
		if err := <-done; err != nil {
			t.Fatal(err)
		}
		f.ix.holdFile = ""
		tree := f.ix.P.GufiIndex
		for _, p := range []string{"beta/inner", "beta/inner/db.db", "beta/inner/deep"} {
			if got := access(t, filepath.Join(tree, p)); got != closed {
				t.Errorf("whole %v: %s, read before it was replaced: %s", whole, p, got)
			}
		}
		if got := access(t, filepath.Join(tree, "beta")); got != "group::r-x other::r-x" {
			t.Errorf("whole %v: beta: %s", whole, got)
		}
		// A pass alone does not open it, and a sync reads it again.
		if st := f.ix.mirrorAll(context.Background(), func(string) {}); !st["beta/inner"] || access(t, filepath.Join(tree, "beta", "inner")) != closed {
			t.Errorf("whole %v: a pass: %v, %s", whole, st, access(t, filepath.Join(tree, "beta", "inner")))
		}
		f.ix.Sweep(context.Background(), func(string) {})
		if got := access(t, filepath.Join(tree, "beta", "inner")) + ", " + access(t, filepath.Join(tree, "beta", "inner", "db.db")); got != "group::r-x other::r-x, group::r-- other::r--" {
			t.Errorf("whole %v: read again: %s", whole, got)
		}
		if exists(filepath.Join(tree, "beta", "inner", "deep")) || access(t, filepath.Join(tree, "beta", "kept")) != closed {
			t.Errorf("whole %v: after a sync, what was in the private folder", whole)
		}
	}
}

// inText reports whether the job running is past GUFI's own step.
func (f *fixture) inText() bool {
	f.ix.mu.Lock()
	defer f.ix.mu.Unlock()
	if f.ix.current == nil {
		return false
	}
	for _, p := range f.ix.current.pub.Phases {
		if p.ID == "text" {
			return p.State == "running"
		}
	}
	return false
}
