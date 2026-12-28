package index

import (
	"context"
	"os"
	"path/filepath"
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
