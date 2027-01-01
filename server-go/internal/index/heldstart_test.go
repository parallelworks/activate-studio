package index

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// The look at start finds a folder below the main folder held, where the
// last pass recorded it as a mount, before any sync; a drive that does not
// answer does not hold up the start, and is left to the first sync.
func TestTheLookAtStartIsBounded(t *testing.T) {
	f := newFixture(t)
	beta := filepath.Join(f.kb, "beta")
	alpha := filepath.Join(f.kb, "alpha")
	asMounts(t, beta, alpha)
	f.build()
	f.ix.Sweep(context.Background(), func(string) {})
	for _, d := range []string{beta, alpha} {
		os.Rename(d, d+"-away")
		os.Mkdir(d, 0o755)
	}
	// alpha's drive does not answer.
	stuck := make(chan struct{})
	t.Cleanup(func() { close(stuck) })
	startLookAt = func(rel string) {
		if rel == "alpha" {
			<-stuck
		}
	}
	t.Cleanup(func() { startLookAt = nil })
	was := startLookWait
	startLookWait = 300 * time.Millisecond
	t.Cleanup(func() { startLookWait = was })
	f.ix.mu.Lock()
	f.ix.heldFolders = nil // a new start
	f.ix.mu.Unlock()
	began := time.Now()
	f.ix.LookAtStart()
	if took := time.Since(began); took > 2*time.Second {
		t.Fatalf("the look took %s", took)
	}
	if h := f.ix.HeldFolders(); len(h) != 1 || h[0] != (HeldFolder{Rel: "beta", Other: true}) {
		t.Fatalf("held at start: %v", h)
	}
	// The first sync finds alpha.
	f.ix.Sweep(context.Background(), func(string) {})
	if h := f.ix.HeldFolders(); len(h) != 2 {
		t.Fatalf("held after the first sync: %v", h)
	}
}

// Nothing is looked at for a folder that was no mount, one with its
// inode, or one that holds a file: a folder moved aside and made again is
// not held at start, and neither is the main folder its owner emptied.
func TestTheLookAtStartHoldsOnlyMounts(t *testing.T) {
	f := newFixture(t)
	beta := filepath.Join(f.kb, "beta")
	f.build()
	f.ix.Sweep(context.Background(), func(string) {})
	os.Rename(beta, beta+"-old")
	os.Mkdir(beta, 0o755)
	f.ix.LookAtStart()
	if h := f.ix.HeldFolders(); len(h) != 0 {
		t.Fatalf("a folder that was no mount held at start: %v", h)
	}
	if e, _ := f.ix.FolderEmpty(); e {
		t.Fatal("the main folder held at start")
	}
}

// Folders held at start, one inside another and side by side: only the
// outer one of each is held, outer folders first, whatever order the look
// ends in.
func TestTheLookAtStartHoldsTheOuterFolder(t *testing.T) {
	f := newFixture(t)
	var mounts []string
	for _, d := range []string{"a/z", "b", "m", "m/n"} {
		abs := filepath.Join(f.kb, filepath.FromSlash(d))
		os.MkdirAll(abs, 0o755)
		os.WriteFile(filepath.Join(abs, "notes.md"), []byte("in "+d), 0o644)
		mounts = append(mounts, abs)
	}
	asMounts(t, mounts...)
	f.build()
	f.ix.Sweep(context.Background(), func(string) {})
	// Every drive gone: m's mount point holds n's, empty.
	for _, d := range []string{"a/z", "b", "m"} {
		abs := filepath.Join(f.kb, filepath.FromSlash(d))
		os.Rename(abs, abs+"-away")
		os.Mkdir(abs, 0o755)
	}
	os.Mkdir(filepath.Join(f.kb, "m", "n"), 0o755)
	f.ix.mu.Lock()
	f.ix.heldFolders = nil // a new start
	f.ix.mu.Unlock()
	f.ix.LookAtStart()
	want := []HeldFolder{{Rel: "b", Other: true}, {Rel: "m", Other: true}, {Rel: "a/z", Other: true}}
	if h := f.ix.HeldFolders(); !slices.Equal(h, want) {
		t.Fatalf("held at start: %v, want %v", h, want)
	}
}

// outermost orders by depth, then by name: a folder that a folder found
// holds is dropped in any order the look ends in, also where an order by
// depth or by name would put it first (this order of 61 did).
func TestOutermost(t *testing.T) {
	order := []string{"f/f", "o", "x/h", "j/v/f", "g", "o/f", "h/m/z", "p", "f/d/c", "r/h/o", "n", "t/j/g", "s", "h", "x", "s/v", "o/s/f", "i/k/g", "q/k/a", "n/e", "z/e/f", "j/d/r", "e", "l", "v/h", "q", "i/m/i", "m", "a/z", "m/n", "y", "i/j", "o/s/l", "j/e/y", "h/b/h", "j", "w/q", "u/g/g", "f/l/r", "r/z/o", "i/d", "b/c/n", "q/j/s", "c", "p/w", "z", "p/f", "u", "r", "k/c/o", "p/n", "y/q", "l/j", "n/w/r", "i/s", "h/h/q", "f/y", "b", "b/r", "l/i", "q/l/f"}
	for _, got := range [][]string{order, {"b", "a/z", "m/n", "m"}, {"m/n", "m", "a/z", "b"}} {
		var found []startHold
		for _, rel := range got {
			found = append(found, startHold{rel: rel})
		}
		top, held := outermost(found)
		if top {
			t.Fatal("top")
		}
		for i, h := range held {
			for _, o := range held {
				if strings.HasPrefix(h.Rel, o.Rel+"/") {
					t.Fatalf("%s held under %s", h.Rel, o.Rel)
				}
			}
			if i > 0 && strings.Count(held[i-1].Rel, "/") > strings.Count(h.Rel, "/") {
				t.Fatalf("%s before %s", held[i-1].Rel, h.Rel)
			}
		}
	}
	top, held := outermost([]startHold{{rel: "m/n"}, {rel: "b", other: true}, {rel: ""}})
	if !top || len(held) != 2 || held[0] != (HeldFolder{Rel: "b", Other: true}) {
		t.Fatalf("top %v, held %v", top, held)
	}
}

// The main folder on a drive that does not answer: the start goes on
// after startLookWait, whether the folder was indexed before is part of
// the look, and nothing is held.
func TestTheLookAtStartIsBoundedFromItsFirstLook(t *testing.T) {
	f := newFixture(t)
	f.build()
	f.ix.Sweep(context.Background(), func(string) {})
	stuck := make(chan struct{})
	t.Cleanup(func() { close(stuck) })
	startLookBegins = func() { <-stuck }
	t.Cleanup(func() { startLookBegins = nil })
	was := startLookWait
	startLookWait = 300 * time.Millisecond
	t.Cleanup(func() { startLookWait = was })
	began := time.Now()
	f.ix.LookAtStart()
	if took := time.Since(began); took > 2*time.Second {
		t.Fatalf("the look took %s", took)
	}
	if e, _ := f.ix.FolderEmpty(); e || len(f.ix.HeldFolders()) != 0 {
		t.Fatal("held at start")
	}
}

func TestNothingIn(t *testing.T) {
	root := t.TempDir()
	os.MkdirAll(filepath.Join(root, "lost+found"), 0o755)
	write(t, filepath.Join(root, ".DS_Store"), "x")
	if !nothingIn(root, nil) {
		t.Fatal("a mount point with a file manager's file")
	}
	write(t, filepath.Join(root, "a", "b", "c.md"), "x")
	if nothingIn(root, nil) {
		t.Fatal("a file deep below")
	}
	if nothingIn(filepath.Join(root, "none"), nil) {
		t.Fatal("a folder not there")
	}
	link := filepath.Join(t.TempDir(), "link")
	os.Symlink(root, link)
	if nothingIn(link, nil) {
		t.Fatal("a folder through a link")
	}
}
