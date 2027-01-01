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

	"github.com/parallelworks/activate-studio/server-go/internal/app"
	"github.com/parallelworks/activate-studio/server-go/internal/config"
)

// holder is a live process that IndexLock takes for a Studio, holding the
// index lock of f's INDEX_BASE.
func holder(f *fixture) {
	f.t.Helper()
	c := exec.Command("sleep", "600")
	c.Args[0] = "studio-server"
	if err := c.Start(); err != nil {
		f.t.Fatal(err)
	}
	f.t.Cleanup(func() { c.Process.Kill(); c.Wait() })
	// Start can return before the process has its own command line: its
	// /proc cmdline reads empty, or as this test's, for a moment.
	for end := time.Now().Add(10 * time.Second); !app.IsStudio(c.Process.Pid); time.Sleep(time.Millisecond) {
		if time.Now().After(end) {
			f.t.Fatal("the holder is not taken for a Studio")
		}
	}
	os.WriteFile(filepath.Join(f.base, ".studio-instance"), []byte(fmt.Sprintf(`{"pid":%d,"port":7710}`, c.Process.Pid)), 0o644)
}

// withoutTheLock is a second process over f's INDEX_BASE whose wait for the
// lock is over: another holds it.
func withoutTheLock(f *fixture) *fixture {
	f.t.Helper()
	holder(f)
	b := f.otherProcess()
	if b.a.Lock.Acquire(context.Background(), func(string) {}, 0) {
		f.t.Fatal("the second process got the lock")
	}
	b.ix.othersIndex()
	return b
}

func sameFile(t *testing.T, a, b string) bool {
	t.Helper()
	sa, err := os.Stat(a)
	if err != nil {
		t.Fatal(err)
	}
	sb, err := os.Stat(b)
	return err == nil && os.SameFile(sa, sb)
}

// Sync on a second Studio, with the setting on, is refused as Build is: it
// looks in no database of the first's tree, writes none of its notes and
// leaves its top folder as it is. So are turning it off and building.
func TestSyncOnTheSecondIsRefusedAsBuildIs(t *testing.T) {
	later(t, time.Hour)
	a := rollupFixture(t)
	tree := a.ix.P.GufiIndex
	notes := a.ix.rollFile(tree)
	keep := filepath.Join(t.TempDir(), "notes")
	if err := os.Link(notes, keep); err != nil {
		t.Fatal(err)
	}
	top := access(t, tree)
	b := withoutTheLock(a)
	n := opens(t)
	code, _, build := b.do("POST", "/api/index/build", map[string]any{})
	if code != 409 || !strings.Contains(build, "Another Studio") {
		t.Fatalf("build: %d %s", code, build)
	}
	code, _, sync := b.do("POST", "/api/index/sweep", map[string]any{})
	if code != 409 || sync != build {
		t.Errorf("sync: %d %s, build: %s", code, sync, build)
	}
	if got := b.ix.Sweep(context.Background(), func(string) {}); len(got) != 0 {
		t.Errorf("the sync itself: %v", got)
	}
	code, _, off := b.do("POST", "/api/index/access", map[string]any{"on": false, "confirm": true})
	if code != 409 || !strings.Contains(off, "Another Studio") {
		t.Errorf("off: %d %s", code, off)
	}
	if n.Load() != 0 || !sameFile(t, notes, keep) || access(t, tree) != top || !a.ix.savedAccess().On {
		t.Errorf("the second changed the first's: databases opened %d, the same notes %v, top %s, still on %v", n.Load(), sameFile(t, notes, keep), access(t, tree), a.ix.savedAccess().On)
	}
}

// Syncs pressed on the second while the first syncs changes never close
// the first's tree.
func TestSyncsOnTheSecondWhileTheFirstSyncs(t *testing.T) {
	later(t, time.Hour)
	a := rollupFixture(t)
	tree := a.ix.P.GufiIndex
	b := withoutTheLock(a)
	stop, done := make(chan struct{}), make(chan int)
	go func() {
		n := 0
		for {
			select {
			case <-stop:
				done <- n
				return
			default:
				b.ix.Sweep(context.Background(), func(string) {})
				n++
			}
		}
	}()
	shut := 0
	for i := range 25 {
		write(t, filepath.Join(a.kb, "teams", "g1", fmt.Sprintf("n%d.md", i)), "word\n")
		a.sync()
		if access(t, tree) == closed {
			shut++
		}
	}
	close(stop)
	t.Logf("syncs on the second: %d", <-done)
	if shut > 0 || access(t, tree) == closed || a.accessView().Failed != "" {
		t.Errorf("the first's tree closed after %d of its 25 syncs; now %s; failed %q", shut, access(t, tree), a.accessView().Failed)
	}
}

// An account leaves a group and Sync is pressed on the second: what the
// first's syncs make of it is as if the second had done nothing.
func TestAGroupLeftIsTheFirstsToSettle(t *testing.T) {
	run := func(second bool) (string, string) {
		os.RemoveAll(recordsDir())
		f, member, db := readByGroup(t)
		g := f.boot(f.kb).settled()
		g.sync()
		say := func() string { return fmt.Sprint(words(t, db), " ", access(t, db)) }
		write(t, member, "54321\n")
		if second {
			b := withoutTheLock(g)
			if code, _, body := b.do("POST", "/api/index/sweep", map[string]any{}); code != 409 {
				t.Errorf("sync on the second: %d %s", code, body)
			}
		}
		g.sync()
		first := say()
		g.sync()
		return first, say()
	}
	a1, a2 := run(false)
	b1, b2 := run(true)
	if a1 != b1 || a2 != b2 {
		t.Errorf("the first alone: %s | %s\nwith Sync pressed on the second: %s | %s", a1, a2, b1, b2)
	}
}

// While a second process still waits to know whether it may do the index
// work, nothing changes the index there where the setting is on: Sync,
// Build and turning it off are refused, and say why.
func TestNothingChangesTheIndexWhileTheLockIsAwaited(t *testing.T) {
	later(t, time.Hour)
	a := rollupFixture(t)
	tree := a.ix.P.GufiIndex
	holder(a)
	b := a.otherProcess()
	waited := make(chan bool)
	go func() { waited <- b.a.Lock.Acquire(context.Background(), func(string) {}, 3*time.Second) }()
	for range 100 {
		if b.a.Lock.Waiting() {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	n := opens(t)
	for _, r := range []struct {
		path string
		body map[string]any
	}{
		{"/api/index/sweep", map[string]any{}},
		{"/api/index/build", map[string]any{}},
		{"/api/index/access", map[string]any{"on": false, "confirm": true}},
	} {
		if code, _, body := b.do("POST", r.path, r.body); code != 409 || !strings.Contains(body, "is finding out whether another Studio") {
			t.Errorf("%s while it waits: %d %s", r.path, code, body)
		}
	}
	if <-waited {
		t.Fatal("the second process got the lock")
	}
	if n.Load() != 0 || !a.ix.savedAccess().On || !exists(filepath.Join(tree, "db.db")) {
		t.Errorf("databases opened %d, still on %v, the tree there %v", n.Load(), a.ix.savedAccess().On, exists(filepath.Join(tree, "db.db")))
	}
}

// With the setting off, Sync on a Studio without the lock answers as on
// main: 200, nothing changed, the refusal of its job kept as the last error.
func TestSyncWithoutTheLockOffAsOnMain(t *testing.T) {
	f := newFixture(t)
	if j := f.finished(mustBuild(t, f.ix).ID); j.State != "done" {
		t.Fatalf("build %s", j.State)
	}
	holder(f)
	if f.a.Lock.Acquire(context.Background(), func(string) {}, 0) {
		t.Fatal("got the lock")
	}
	write(t, filepath.Join(f.kb, "alpha", "more.md"), "more\n")
	later := time.Now().Add(2 * time.Second)
	os.Chtimes(filepath.Join(f.kb, "alpha"), later, later)
	code, m, body := f.do("POST", "/api/index/sweep", map[string]any{})
	if code != 200 || len(m["changed"].([]any)) != 0 {
		t.Errorf("%d %s", code, body)
	}
	f.ix.mu.Lock()
	last := f.ix.status.LastError
	f.ix.mu.Unlock()
	if last == nil || !strings.Contains(*last, "Another Studio") {
		t.Errorf("last error: %v", last)
	}
}

// A start that finds the setting not known itself (the sync state not put
// in place, the tree put back from an older copy) is no ordinary check: an
// administrator decides, and the card says nothing of a look.
func TestAStartFoundNotKnownWaitsForAnAdministrator(t *testing.T) {
	later(t, time.Hour)
	g := rollupFixture(t)
	h := g.bootBefore(g.kb)
	h.ix.beginLooking()
	if !h.a.FolderChecking() {
		t.Fatal("not checking at the start")
	}
	h.ix.treePutBack("the index was put back from an older copy")
	h.ix.openAtStart(context.Background())
	v := h.accessView()
	if h.a.FolderState() != app.FoldersNotKnown || h.a.FolderWait() != app.WaitAdministrator || v.Looking != "" || v.State != "notKnown" {
		t.Errorf("%v, waits for %v, card %s %q", h.a.FolderState(), h.a.FolderWait(), v.State, v.Looking)
	}
}

// The start's pass fails: the library opens at the next sync that can
// finish, not by itself: the next on its own, or one asked for where syncs
// run only by hand. The card says why, and no look; a sync once the cause
// is gone opens it.
func TestAFailedStartsPassWaitsForASync(t *testing.T) {
	later(t, time.Hour)
	g := rollupFixture(t)
	h := g.bootBefore(g.kb)
	h.ix.beginLooking()
	h.ix.passing = func() { os.Rename(g.kb, g.kb+".away") }
	t.Cleanup(func() { os.Rename(g.kb+".away", g.kb) })
	h.ix.openAtStart(context.Background())
	v := h.accessView()
	want := app.WaitNextSync
	if v.ByHand {
		want = app.WaitSyncByHand
	}
	if h.a.FolderState() != app.FoldersNotKnown || h.a.FolderWait() != want || v.Failed == "" || v.Looking != "" {
		t.Errorf("failed: %v, waits for %v, failed %q, looking %q, by hand %v", h.a.FolderState(), h.a.FolderWait(), v.Failed, v.Looking, v.ByHand)
	}
	h.ix.passing = nil
	os.Rename(g.kb+".away", g.kb)
	h.sync()
	if h.a.FolderState() != app.FoldersOn || h.a.FolderChecking() || h.accessView().Failed != "" {
		t.Errorf("after a sync: %v, failed %q", h.a.FolderState(), h.accessView().Failed)
	}
}

// A start that never had the setting on does not look for notes.
func TestANeverOnStartLeavesNotesAlone(t *testing.T) {
	f := newFixture(t)
	if f.ix.inUse.Chosen || f.ix.inUse.State != config.IndexOff {
		t.Fatalf("%+v", f.ix.inUse)
	}
	dir := filepath.Join(f.base, rollDir)
	os.MkdirAll(dir, 0o700)
	f.ix.beginLooking()
	if !exists(dir) {
		t.Error("a start that never had it on removed the notes' folder")
	}
}
