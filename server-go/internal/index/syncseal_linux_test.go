package index

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/app"
)

// settled waits for what a start set going, a build among it.
func (f *fixture) settled() *fixture {
	f.t.Helper()
	end := time.Now().Add(90 * time.Second)
	for f.ix.Running() && time.Now().Before(end) {
		time.Sleep(5 * time.Millisecond)
	}
	return f
}

// sync is one sync, as the timer runs it.
func (f *fixture) sync() { f.ix.Sweep(context.Background(), func(string) {}) }

// A protected tree whose sync state is not its own: an older version's
// sync between two runs, the tree put back from an older copy, the state
// deleted or emptied, or put aside and pruned while four other main
// folders were in use. A file made private meanwhile is never read again
// by a sync that trusts that state, and its text stays in a database
// every account can read, with the state saying on. Each must come out
// closed, built whole, and on only once it is.
func TestASyncStateNotOfItsTree(t *testing.T) {
	apart(t)
	if _, err := exec.LookPath("getfacl"); err != nil {
		t.Skip(err)
	}
	cases := map[string]func(f, g *fixture, plan string){
		"an older version synced in between": func(f, g *fixture, plan string) {
			os.Chmod(plan, 0o600)
			// What its sync leaves: the state of the plain tree, saying
			// every folder is read as it is now, written as it writes it.
			s, scan := g.ix.sweepSnapshot()
			sweepWrite(s, LoadCtimes(g.ix.P.SweepState), scan, nil).writePlain(g.ix.P.SweepState, g.ix.P.DepthState)
		},
		"the tree put back from an older copy": func(f, g *fixture, plan string) {
			tree := g.ix.P.GufiIndex
			copyOf := filepath.Join(t.TempDir(), "copy")
			if out, err := exec.Command("cp", "-a", tree, copyOf).CombinedOutput(); err != nil {
				t.Fatalf("%v %s", err, out)
			}
			os.Chmod(plan, 0o600)
			g.sync()
			os.RemoveAll(tree)
			if out, err := exec.Command("cp", "-a", copyOf, tree).CombinedOutput(); err != nil {
				t.Fatalf("%v %s", err, out)
			}
		},
		"the sync state deleted": func(f, g *fixture, plan string) {
			os.Chmod(plan, 0o600)
			os.Remove(g.ix.P.SweepState)
		},
		"the ctime record emptied": func(f, g *fixture, plan string) {
			os.Chmod(plan, 0o600)
			os.WriteFile(CtimePath(g.ix.P.SweepState), nil, 0o644)
		},
		"four other main folders, then back": func(f, g *fixture, plan string) {
			for i, n := range []string{"a", "b", "c", "d"} {
				kb := filepath.Join(filepath.Dir(f.kb), "o"+n)
				write(t, filepath.Join(kb, "x.md"), "x\n")
				h := f.boot(kb)
				if j, err := h.ix.StartBuild(); err == nil {
					h.finished(j.ID)
				}
				if i == 0 {
					os.Chmod(plan, 0o600)
				}
			}
		},
	}
	for name, event := range cases {
		t.Run(name, func(t *testing.T) {
			f := stepsFixture(t, false)
			plan := filepath.Join(f.kb, "open", "plan.md")
			write(t, plan, "qzjvplan\n")
			f.build()
			f.setAccess(true, "")
			g := f.boot(f.kb)
			g.sync()
			if g.a.FolderState() != app.FoldersOn || !hasText(t, g.ix.P.GufiIndex, "qzjvplan") {
				t.Fatalf("not on with the plan's text: %v", g.a.FolderState())
			}
			time.Sleep(1100 * time.Millisecond)
			event(f, g, plan)
			check := func(h *fixture, what string) {
				t.Helper()
				for _, db := range openText(t, filepath.Dir(f.kb), "qzjvplan") {
					t.Errorf("%s: state %v, and %s opens the text of a file made private", what, h.a.FolderState(), db)
				}
				safe(t, h, what)
			}
			h := f.boot(f.kb).settled()
			check(h, "started")
			h.sync()
			check(h, "synced")
			h = f.boot(f.kb).settled()
			h.sync()
			check(h, "started again, synced")
			if h.a.FolderState() != app.FoldersOn {
				t.Errorf("not on again once built whole: %v %s", h.a.FolderState(), h.ix.unknown)
			}
		})
	}
}

// Syncs with the setting on keep it on: each leaves its record of what it
// saw sealed, so a start after it agrees, and nothing is built again.
func TestSyncsKeepItOn(t *testing.T) {
	apart(t)
	if _, err := exec.LookPath("getfacl"); err != nil {
		t.Skip(err)
	}
	f := stepsFixture(t, true)
	g := f.boot(f.kb).settled()
	for i := range 3 {
		time.Sleep(1100 * time.Millisecond)
		write(t, filepath.Join(f.kb, "open", fmt.Sprintf("n%d.md", i)), "qzjvnew\n")
		os.Chmod(filepath.Join(f.kb, "open", "note.md"), []os.FileMode{0o600, 0o644, 0o600}[i])
		g.sync()
		g = f.boot(f.kb).settled()
		if g.a.FolderState() != app.FoldersOn || g.ix.inUse.Rebuild {
			t.Fatalf("after sync %d: %v %s", i+1, g.a.FolderState(), g.ix.unknown)
		}
	}
}

// The index built again whole at start stays closed until the start that
// puts it in use: a file made private between the build and that start is
// not open in it before, and the first sync of that start, which it asks
// for at once, reads it again, as after any stop.
func TestARebuildOpensOnlyWhenInUse(t *testing.T) {
	apart(t)
	if _, err := exec.LookPath("getfacl"); err != nil {
		t.Skip(err)
	}
	f := stepsFixture(t, false)
	plan := filepath.Join(f.kb, "open", "plan.md")
	write(t, plan, "qzjvplan\n")
	f.build()
	f.setAccess(true, "")
	g := f.boot(f.kb)
	g.sync()
	os.WriteFile(CtimePath(g.ix.P.SweepState), nil, 0o644)
	h := f.boot(f.kb).settled()
	if !h.ix.inUse.Rebuild || !h.accessView().Moved {
		t.Fatalf("not built again: %+v", h.ix.inUse)
	}
	time.Sleep(1100 * time.Millisecond)
	os.Chmod(plan, 0o600)
	for _, db := range openText(t, filepath.Dir(f.kb), "qzjvplan") {
		t.Errorf("built again, before the start that uses it: %s opens a file made private since", db)
	}
	h.sync()
	safe(t, h, "built again, synced")
	k := f.boot(f.kb).settled()
	if k.a.FolderState() != app.FoldersOn {
		t.Fatalf("not on at the next start: %v %s", k.a.FolderState(), k.ix.unknown)
	}
	k.sync()
	for _, db := range openText(t, filepath.Dir(f.kb), "qzjvplan") {
		t.Errorf("in use and synced: %s opens a file made private before it was", db)
	}
	if access(t, filepath.Join(k.ix.P.GufiIndex, "open")) == closed {
		t.Error("the folder still open in the library is closed in the index")
	}
}

// The rebuild a start begins is moved in the moment it ends: whatever sees
// the job ended (settled, a page asking Running) sees it moved, with no
// gap after it in which it seems built and not in use from the next start.
func TestARebuildIsMovedTheMomentItEnds(t *testing.T) {
	apart(t)
	if _, err := exec.LookPath("getfacl"); err != nil {
		t.Skip(err)
	}
	for i := range 5 {
		f := stepsFixture(t, false)
		write(t, filepath.Join(f.kb, "open", "plan.md"), "qzjvplan\n")
		f.build()
		f.setAccess(true, "")
		g := f.boot(f.kb)
		g.sync()
		os.WriteFile(CtimePath(g.ix.P.SweepState), nil, 0o644)
		h := f.boot(f.kb)
		if !h.ix.inUse.Rebuild {
			t.Fatalf("not built again: %+v", h.ix.inUse)
		}
		for end := time.Now().Add(90 * time.Second); h.ix.Running() && time.Now().Before(end); {
		}
		h.ix.mu.Lock()
		moved := h.ix.access.moved
		h.ix.mu.Unlock()
		if !moved {
			t.Fatalf("start %d: the rebuild ended and is not moved in yet", i)
		}
	}
}

// The start that puts a tree built apart in use cannot move its sync state
// in (INDEX_BASE refuses writes): that run is not known and syncs nothing,
// the tree stays closed, and the state is kept for the next start, which
// uses it once it can.
func TestASyncStateThatCannotBePutInPlace(t *testing.T) {
	if _, err := exec.LookPath("getfacl"); err != nil {
		t.Skip(err)
	}
	if os.Geteuid() == 0 {
		t.Skip("root writes anywhere")
	}
	f := stepsFixture(t, false)
	f.switchAccess(true, "")
	os.Chmod(f.base, 0o500)
	g := f.boot(f.kb).settled()
	os.Chmod(f.base, 0o700)
	if g.a.FolderState() != app.FoldersNotKnown {
		t.Fatalf("on with a sync state that is not its own: %v", g.a.FolderState())
	}
	if st, err := os.Stat(g.ix.P.GufiIndex); err != nil || st.Mode().Perm()&0o077 != 0 {
		t.Errorf("the tree is not closed: %v %v", st, err)
	}
	if !exists(g.ix.nextSyncDir()) {
		t.Fatal("its sync state is not kept")
	}
	h := f.boot(f.kb).settled()
	if h.a.FolderState() != app.FoldersOn {
		t.Fatalf("not on once it can be put in place: %v %s", h.a.FolderState(), h.ix.unknown)
	}
	h.sync()
	safe(t, h, "put in place, synced")
}

// Turned on, and the start that would put the new tree in use comes
// before its place's disk, or with another main folder in use: the sync
// state built with it is kept, and the start that finds it puts the tree
// in use, on, with no whole build.
func TestAPlaceLateAtTheFirstStart(t *testing.T) {
	if _, err := exec.LookPath("getfacl"); err != nil {
		t.Skip(err)
	}
	for _, how := range []string{"its disk late", "another main folder first"} {
		t.Run(how, func(t *testing.T) {
			f := stepsFixture(t, false)
			g := f.boot(f.kb).settled()
			g.switchAccess(true, "")
			pl := f.place()
			switch how {
			case "its disk late":
				os.Rename(pl, pl+"-away")
				os.Mkdir(pl, 0o755)
				if h := f.boot(f.kb).settled(); h.a.FolderState() != app.FoldersNotKnown {
					t.Fatalf("its disk not there: %v", h.a.FolderState())
				}
				os.Remove(pl)
				os.Rename(pl+"-away", pl)
			case "another main folder first":
				other := filepath.Join(filepath.Dir(f.kb), "other")
				write(t, filepath.Join(other, "o.md"), "another folder\n")
				f.boot(other).settled()
			}
			h := f.boot(f.kb)
			rebuild := h.ix.inUse.Rebuild
			h.settled()
			if h.a.FolderState() != app.FoldersOn || rebuild {
				t.Fatalf("the start that finds it: %v rebuild %v %q", h.a.FolderState(), rebuild, h.ix.unknown)
			}
			safe(t, h, how)
		})
	}
}
