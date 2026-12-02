package index

import (
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// keepFiles are the clones (db.db.keep) under root.
func keepFiles(root string) []string {
	var out []string
	filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err == nil && strings.HasSuffix(p, ".keep") {
			out = append(out, p)
		}
		return nil
	})
	return out
}

// A sync's text phase takes the clones of the previous index started ahead
// (startClonesAhead): their rows are kept though the previous db.db is gone
// by the time the phase writes, they end as a fresh write's, and the clones
// it takes no rows from are removed when it ends.
func TestATextPhaseTakesTheClonesMadeAhead(t *testing.T) {
	if !haveGufi() {
		t.Skipf("no GUFI in %s", gufiBin)
	}
	dir := t.TempDir()
	kb, cache := filepath.Join(dir, "kb"), filepath.Join(dir, "extract")
	for _, f := range []string{"a.txt", "b.txt", "c.md"} {
		write(t, filepath.Join(kb, "d", f), "the quokka in "+f+" and the numbat, with field notes\n")
	}
	// e has nothing to read: no rows are ever taken from its clone.
	os.MkdirAll(filepath.Join(kb, "e"), 0o755)
	queries := []string{"quokka", "numbat", "edited", "\"field notes\""}
	n := 0
	tree := func() string {
		t.Helper()
		n++
		out := filepath.Join(dir, fmt.Sprint("ix", n))
		os.MkdirAll(out, 0o755)
		if b, err := exec.Command(filepath.Join(gufiBin, "gufi_dir2index"), "-x", kb, out).CombinedOutput(); err != nil {
			t.Fatalf("gufi_dir2index: %v %s", err, b)
		}
		return filepath.Join(out, "kb")
	}
	db := func(root string) string { return filepath.Join(root, "d", "db.db") }
	words := func(root, previous string, ahead *clonesAhead) WordsResult {
		t.Helper()
		res, err := WriteWords(t.Context(), WordsOptions{KBRoot: kb, Index: root, Cache: cache, Jobs: 2, Previous: previous, ahead: ahead})
		if err != nil {
			t.Fatal(err)
		}
		return res
	}
	live := tree()
	words(live, "", nil)
	write(t, filepath.Join(kb, "d", "b.txt"), "the quokka in b.txt, edited\n")
	fresh := tree()
	words(fresh, "", nil)
	for _, c := range []struct {
		name  string
		ahead bool
		kept  int
	}{{"clones made ahead", true, 2}, {"no clones made ahead", false, 0}} {
		root := tree()
		var a *clonesAhead
		if c.ahead {
			// As many as WriteWords writes at once, in its order.
			a = startClonesAhead(root, live, false, 2)
			_, top := a.clones[filepath.Join(root, "db.db")]
			_, d := a.clones[db(root)]
			if len(a.clones) != 2 || !top || !d {
				t.Fatalf("%s: clones %v", c.name, a.clones)
			}
			for _, cl := range a.clones {
				if err := cl.wait(); err != nil {
					t.Fatalf("%s: %v", c.name, err)
				}
			}
			if k := keepFiles(root); len(k) != 2 {
				t.Fatalf("%s: clones %v", c.name, k)
			}
		}
		// A clone started from here on finds no previous db.db.
		if err := os.Rename(db(live), db(live)+".away"); err != nil {
			t.Fatal(err)
		}
		res := words(root, live, a)
		if err := os.Rename(db(live)+".away", db(live)); err != nil {
			t.Fatal(err)
		}
		if res.Kept != c.kept || res.Files != 3 {
			t.Fatalf("%s: %+v, want %d kept of 3", c.name, res, c.kept)
		}
		checkWords(t, db(root))
		if got, want := wordsState(t, db(root), queries), wordsState(t, db(fresh), queries); got != want {
			t.Fatalf("%s: the words differ from a fresh write's:\n%s\nwant\n%s", c.name, got, want)
		}
		if k := keepFiles(root); len(k) != 0 {
			t.Fatalf("%s: clones left: %v", c.name, k)
		}
	}
	// One folder alone: its own clone only.
	root := tree()
	a := startClonesAhead(root, live, true, 8)
	if _, ok := a.clones[filepath.Join(root, "db.db")]; !ok || len(a.clones) != 1 {
		t.Fatalf("the top folder alone: clones %v", a.clones)
	}
	a.discard()
	a = startClonesAhead(filepath.Join(root, "d"), filepath.Join(live, "d"), true, 8)
	if _, ok := a.clones[db(root)]; !ok || len(a.clones) != 1 {
		t.Fatalf("one folder alone: clones %v", a.clones)
	}
	a.discard()
	if k := keepFiles(root); len(k) != 0 {
		t.Fatalf("discarded clones left: %v", k)
	}
}

// A sync starts its clones of the previous index once its names phase has
// made the tree, so they are made while its text phase is still waiting;
// none is left when the sync ends, done or stopped.
func TestASyncClonesThePreviousIndexAhead(t *testing.T) {
	f := newFixture(t)
	if j := f.finished(mustBuild(t, f.ix).ID); j.State != "done" {
		t.Fatalf("build %s %v", j.State, j.Error)
	}
	hold := filepath.Join(t.TempDir(), "hold")
	f.ix.holdFile = hold
	held := func(rel string, clones int) IndexJob {
		t.Helper()
		write(t, hold, "")
		j, err := f.ix.Enqueue(rel)
		if err != nil {
			t.Fatal(err)
		}
		end := time.Now().Add(30 * time.Second)
		for {
			cur, _ := f.ix.Job(j.ID)
			k := keepFiles(f.base)
			if len(cur.Phases) > 2 && cur.Phases[2].State == "running" && len(k) == clones {
				return cur
			}
			if time.Now().After(end) {
				t.Fatalf("%q: %s with clones %v, want %d while its text phase is held", rel, phaseStates(cur), k, clones)
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
	for _, c := range []struct {
		rel, file string
		clones    int
	}{{"alpha", "alpha/note.md", 1}, {"beta", "beta/inner/note.md", 2}, {"", "README.md", 1}} {
		write(t, filepath.Join(f.kb, c.file), "now about the numbat\n")
		j := held(c.rel, c.clones)
		os.Remove(hold)
		if j := f.finished(j.ID); j.State != "done" {
			t.Fatalf("%q: %s %v", c.rel, j.State, j.Error)
		}
		if k := keepFiles(f.base); len(k) != 0 {
			t.Fatalf("%q: clones left: %v", c.rel, k)
		}
		db := filepath.Join(f.ix.P.GufiIndex, filepath.Dir(c.file), "db.db")
		if got := wordsState(t, db, []string{"numbat"}); !strings.Contains(got, "now about the [numbat]") {
			t.Fatalf("%q: the synced words lack the new text:\n%s", c.rel, got)
		}
	}
	write(t, filepath.Join(f.kb, "alpha", "note.md"), "about the wombat again\n")
	j := held("alpha", 1)
	if n := f.ix.CancelAll(); n != 1 {
		t.Fatalf("stopped %d", n)
	}
	if j := f.finished(j.ID); j.State != "cancelled" {
		t.Fatalf("%s %v", j.State, j.Error)
	}
	os.Remove(hold)
	if k := keepFiles(f.base); len(k) != 0 {
		t.Fatalf("a stopped sync left clones: %v", k)
	}

	// A sync stopped before its text phase, while a clone is still being
	// made, ends once that clone is made and removed, never removing its
	// staging tree while the clone writes into it.
	release := make(chan struct{})
	began := make(chan struct{}, 8)
	cloneStarted = func() {
		f.ix.CancelAll()
		began <- struct{}{}
		<-release
	}
	t.Cleanup(func() { cloneStarted = nil })
	write(t, filepath.Join(f.kb, "alpha", "note.md"), "about the bilby again\n")
	j, err := f.ix.Enqueue("alpha")
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-began:
	case <-time.After(30 * time.Second):
		t.Fatal("no clone started")
	}
	for end := time.Now().Add(500 * time.Millisecond); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		if cur, _ := f.ix.Job(j.ID); cur.State != "running" {
			close(release)
			t.Fatalf("a sync stopped while its clone was being made ended (%s) before the clone", cur.State)
		}
	}
	close(release)
	if j := f.finished(j.ID); j.State != "cancelled" {
		t.Fatalf("%s %v", j.State, j.Error)
	}
	if k := keepFiles(f.base); len(k) != 0 {
		t.Fatalf("a sync stopped while its clone was being made left it: %v", k)
	}
	if es, _ := filepath.Glob(filepath.Join(f.ix.P.IndexDir, "inc-*")); len(es) != 0 {
		t.Fatalf("a sync stopped while its clone was being made left its staging tree: %v", es)
	}
}

func phaseStates(j IndexJob) string {
	var s []string
	for _, p := range j.Phases {
		s = append(s, p.ID+":"+p.State)
	}
	return strings.Join(s, " ")
}
