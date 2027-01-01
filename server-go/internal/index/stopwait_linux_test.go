package index

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/app"
	"github.com/parallelworks/activate-studio/server-go/internal/config"
)

// A start with a large copy a stop set aside: the library opens while the
// copy is still being removed, in the background; the Studio's stop ends
// that removal between folders, and the next start removes the rest.
func TestALargeSetAsideCopyDoesNotHoldTheStart(t *testing.T) {
	f := withAccess(t, map[string]os.FileMode{"": 0o755})
	aside := filepath.Join(f.ix.P.IndexDir, "gufi.staging-77.gone")
	for i := range 300 {
		write(t, filepath.Join(aside, fmt.Sprintf("d%03d", i), "db.db"), "")
	}
	g := f.again()
	release := make(chan struct{})
	held := make(chan struct{})
	n := 0
	removeBetween = func() {
		if n++; n == 10 {
			close(held)
			<-release
		}
	}
	t.Cleanup(func() { removeBetween = nil })
	if !g.a.Lock.Acquire(context.Background(), func(string) {}, 0) {
		t.Fatal("no index lock")
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go g.ix.Start(ctx, nil)
	select {
	case <-held:
	case <-time.After(30 * time.Second):
		t.Fatal("the set aside copy was not removed in the background")
	}
	for end := time.Now().Add(30 * time.Second); g.a.FolderState() != app.FoldersOn; time.Sleep(5 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("the library did not open while the set aside copy was removed: %v", g.a.FolderState())
		}
	}
	if !exists(aside) {
		t.Fatal("the copy is gone before the library opened")
	}
	drained := make(chan struct{})
	go func() {
		g.a.Drain("the test stops the Studio", 0)
		close(drained)
	}()
	time.Sleep(100 * time.Millisecond)
	close(release)
	select {
	case <-drained:
	case <-time.After(jobStopWait):
		t.Fatal("the stop waited for the whole removal")
	}
	if !exists(aside) {
		t.Error("the stop removed the whole copy rather than ending between folders")
	}
	if !strings.Contains(g.logText(), "the Studio stopped while the staging copies of jobs a stop cut off were removed; the next start goes on (gufi.staging-77)") {
		t.Errorf("the log:\n%s", g.logText())
	}
	h := f.again()
	h.ix.removeStaging()
	h.ix.removals.wg.Wait()
	if exists(aside) {
		t.Error("the next start left the rest of the copy")
	}
	if !strings.Contains(h.logText(), "removed the staging copies of jobs a stop cut off: gufi.staging-77") {
		t.Errorf("the log:\n%s", h.logText())
	}
}

// Two stops in a row: the copy the second sets aside takes a name of its
// own beside the first's, which stays as it was, and the name a job builds
// in is free; the next start removes both.
func TestTwoStopsInARowSetTheirCopiesAside(t *testing.T) {
	f := newFixture(t)
	numberFromOne(f.ix)
	staging := filepath.Join(f.ix.P.IndexDir, "gufi.staging-1")
	write(t, filepath.Join(staging+".gone", "first"), "the first stop's")
	started := make(chan struct{})
	rec, err := f.ix.enqueue("build", "", "test", func(c *jobCtx) error {
		p := c.stagingAt(c.ix.P.GufiIndex, fmt.Sprintf("gufi.staging-%d", c.rec.pub.ID))
		write(t, filepath.Join(p, "kb", "db.db"), "")
		defer c.dropStaging(p)
		close(started)
		<-c.ctx.Done()
		return c.ctx.Err()
	}, "")
	if err != nil {
		t.Fatal(err)
	}
	if rec.pub.ID != 1 {
		t.Fatalf("the job's id is %d", rec.pub.ID)
	}
	<-started
	<-f.drain()
	if exists(staging) {
		t.Error("the copy stays under the name a job builds in")
	}
	if b, _ := os.ReadFile(filepath.Join(staging+".gone", "first")); string(b) != "the first stop's" {
		t.Error("the first stop's copy was changed")
	}
	if !exists(filepath.Join(staging+".gone-1", "kb", "db.db")) {
		t.Error("the second stop's copy is not set aside beside the first's")
	}
	g := f.again()
	g.ix.removeStaging()
	g.ix.removals.wg.Wait()
	for _, p := range []string{staging + ".gone", staging + ".gone-1"} {
		if exists(p) {
			t.Errorf("%s is left after the next start", filepath.Base(p))
		}
	}
}

// A place outside the index folder that a stop cut a build off in, with a
// large copy beside it: the place stays in the record until a start finds
// nothing left beside it, through a stop in the middle of the removal; the
// same where the setting was turned off, whose record is reduced to off
// only then.
func TestAPendingPlaceStaysInTheRecordUntilNothingIsLeftBesideIt(t *testing.T) {
	for _, on := range []bool{true, false} {
		t.Run(fmt.Sprintf("on %v", on), func(t *testing.T) {
			f := withAccess(t, map[string]os.FileMode{"": 0o755})
			if !on {
				f.setAccess(false, "")
			}
			half := filepath.Join(filepath.Dir(f.kb), "half")
			copyAt := filepath.Join(half, ".gufi.staging-8")
			for i := range 300 {
				write(t, filepath.Join(copyAt, fmt.Sprintf("d%03d", i), "db.db"), "")
			}
			was := readAccess(t, f.base)
			was.Pending = filepath.Join(half, "kb")
			if err := config.SaveIndexAccess(f.base, was); err != nil {
				t.Fatal(err)
			}
			release := make(chan struct{})
			held := make(chan struct{})
			n := 0
			removeBetween = func() {
				if n++; n == 10 {
					close(held)
					<-release
				}
			}
			t.Cleanup(func() { removeBetween = nil })
			g := f.again()
			select {
			case <-held:
			case <-time.After(30 * time.Second):
				t.Fatal("the copy beside the place was not removed in the background")
			}
			if a := readAccess(t, f.base); a.Pending != was.Pending {
				t.Errorf("while the copy beside it is removed, the record's place: %q", a.Pending)
			}
			drained := make(chan struct{})
			go func() {
				if !g.a.Lock.Acquire(context.Background(), func(string) {}, 0) {
					t.Error("no index lock")
				}
				g.a.Drain("the test stops the Studio", 0)
				close(drained)
			}()
			time.Sleep(100 * time.Millisecond)
			close(release)
			<-drained
			gone, _ := filepath.Glob(copyAt + ".gone*")
			if len(gone) != 1 {
				t.Fatalf("after the stop, beside the place: %v", gone)
			}
			if a := readAccess(t, f.base); a.Pending != was.Pending {
				t.Errorf("after a stop in the middle of the removal, the record's place: %q", a.Pending)
			}
			// The next start removes the rest; the one after finds nothing.
			h := f.again()
			h.ix.removals.wg.Wait()
			if exists(gone[0]) {
				t.Fatal("the next start left the rest of the copy")
			}
			if a := readAccess(t, f.base); a.Pending != was.Pending {
				t.Errorf("the start that removed the rest cleared the place already: %q", a.Pending)
			}
			f.again()
			a := readAccess(t, f.base)
			if a.Pending != "" {
				t.Errorf("with nothing left beside it, the record's place: %q", a.Pending)
			}
			if !on && (a.On || a.Tree != "" || a.Leftover != "") {
				t.Errorf("turned off, the record once nothing is left: %+v", a)
			}
		})
	}
}

// A person stops a build, and the Studio is quit while the build's copy is
// removed: the copy was set aside first, so the name a job builds in is
// free at once, and the stop ends the removal between folders.
func TestAPersonsStopThenAQuit(t *testing.T) {
	f := newFixture(t)
	numberFromOne(f.ix)
	staging := filepath.Join(f.ix.P.IndexDir, "gufi.staging-1")
	started := make(chan struct{})
	rec, err := f.ix.enqueue("build", "", "test", func(c *jobCtx) error {
		p := c.stagingAt(c.ix.P.GufiIndex, fmt.Sprintf("gufi.staging-%d", c.rec.pub.ID))
		for i := range 300 {
			write(t, filepath.Join(p, fmt.Sprintf("d%03d", i), "db.db"), "")
		}
		defer c.dropStaging(p)
		close(started)
		<-c.ctx.Done()
		return c.ctx.Err()
	}, "")
	if err != nil {
		t.Fatal(err)
	}
	<-started
	release := make(chan struct{})
	held := make(chan struct{})
	n := 0
	removeBetween = func() {
		if n++; n == 10 {
			close(held)
			<-release
		}
	}
	t.Cleanup(func() { removeBetween = nil })
	f.ix.Cancel(rec.pub.ID)
	<-held
	if exists(staging) {
		t.Error("while the copy is removed, it is still under the name a job builds in")
	}
	drained := f.drain()
	time.Sleep(100 * time.Millisecond)
	select {
	case <-drained:
		t.Fatal("the stop was over while the job still removed its copy")
	default:
	}
	close(release)
	select {
	case <-drained:
	case <-time.After(jobStopWait):
		t.Fatal("the stop waited for the whole removal")
	}
	if !exists(staging + ".gone") {
		t.Error("the stop removed the whole copy rather than ending between folders")
	}
	if b, s := f.lastRun(); b != rec.pub.ID || s != "cancelled" {
		t.Errorf("the record's last build: %d %s", b, s)
	}
}

// What cannot be removed in a set aside copy is left, and the rest is
// removed all the same.
func TestARemovalGoesOnPastWhatItCannotRemove(t *testing.T) {
	dir := t.TempDir()
	held := filepath.Join(dir, "copy", "d000", "held.nfs")
	for i := range 5 {
		write(t, filepath.Join(dir, "copy", fmt.Sprintf("d%03d", i), "db.db"), "")
	}
	write(t, held, "")
	removeEntry = func(p string) error {
		if p == held {
			return fmt.Errorf("%s: device or resource busy", p)
		}
		return os.Remove(p)
	}
	t.Cleanup(func() { removeEntry = os.Remove })
	var r removals
	err := r.removeUntil(context.Background(), filepath.Join(dir, "copy"))
	if err == nil || !strings.Contains(err.Error(), "busy") {
		t.Errorf("the error: %v", err)
	}
	left := []string{}
	filepath.Walk(filepath.Join(dir, "copy"), func(p string, _ os.FileInfo, err error) error {
		if err == nil {
			left = append(left, strings.TrimPrefix(p, dir+"/"))
		}
		return nil
	})
	if want := []string{"copy", "copy/d000", "copy/d000/held.nfs"}; strings.Join(left, " ") != strings.Join(want, " ") {
		t.Errorf("left: %v, want %v", left, want)
	}
}

// A tree a stop cut off at a pending place outside the index folder, after
// it was put there: it is set aside in its own folder and removed in the
// background, so the start is not held, and the place stays in the record
// until a start finds neither it nor anything beside it, through a stop in
// the middle of the removal; the same where the setting was turned off.
func TestAPendingTreeIsSetAsideAndRemovedInTheBackground(t *testing.T) {
	for _, on := range []bool{true, false} {
		t.Run(fmt.Sprintf("on %v", on), func(t *testing.T) {
			f := withAccess(t, map[string]os.FileMode{"": 0o755})
			if !on {
				f.setAccess(false, "")
			}
			half := filepath.Join(filepath.Dir(f.kb), "half")
			tree := filepath.Join(half, "kb")
			for i := range 300 {
				write(t, filepath.Join(tree, fmt.Sprintf("d%03d", i), "db.db"), "")
			}
			write(t, filepath.Join(tree, "db.db"), "")
			os.Chmod(tree, 0o755)
			was := readAccess(t, f.base)
			was.Pending = tree
			if err := config.SaveIndexAccess(f.base, was); err != nil {
				t.Fatal(err)
			}
			release := make(chan struct{})
			held := make(chan struct{})
			n := 0
			removeBetween = func() {
				if n++; n == 10 {
					close(held)
					<-release
				}
			}
			t.Cleanup(func() { removeBetween = nil })
			g := f.again()
			select {
			case <-held:
			case <-time.After(30 * time.Second):
				t.Fatal("the tree at the place was not removed in the background")
			}
			gone, _ := filepath.Glob(filepath.Join(half, ".gufi.staging-0.gone*"))
			if exists(tree) || len(gone) != 1 {
				t.Fatalf("while it is removed, the tree is there %v, set aside as %v", exists(tree), gone)
			}
			if st, err := os.Stat(gone[0]); err != nil || st.Mode().Perm() != 0o700 {
				t.Errorf("the set aside tree is not closed: %v %v", st, err)
			}
			if a := readAccess(t, f.base); a.Pending != tree {
				t.Errorf("while the tree is removed, the record's place: %q", a.Pending)
			}
			drained := make(chan struct{})
			go func() {
				if !g.a.Lock.Acquire(context.Background(), func(string) {}, 0) {
					t.Error("no index lock")
				}
				g.a.Drain("the test stops the Studio", 0)
				close(drained)
			}()
			time.Sleep(100 * time.Millisecond)
			close(release)
			<-drained
			if !exists(gone[0]) {
				t.Fatal("the stop removed the whole tree rather than ending between folders")
			}
			if !strings.Contains(g.logText(), "the Studio stopped while what a stop cut off at and beside "+tree+" were removed; the next start goes on (.gufi.staging-0)") {
				t.Errorf("the log:\n%s", g.logText())
			}
			if a := readAccess(t, f.base); a.Pending != tree {
				t.Errorf("after a stop in the middle of the removal, the record's place: %q", a.Pending)
			}
			h := f.again()
			h.ix.removals.wg.Wait()
			if exists(gone[0]) {
				t.Fatal("the next start left the rest of the tree")
			}
			if a := readAccess(t, f.base); a.Pending != tree {
				t.Errorf("the start that removed the rest cleared the place already: %q", a.Pending)
			}
			f.again()
			a := readAccess(t, f.base)
			if a.Pending != "" {
				t.Errorf("with nothing left there, the record's place: %q", a.Pending)
			}
			if !on && (a.On || a.Tree != "" || a.Leftover != "") {
				t.Errorf("turned off, the record once nothing is left: %+v", a)
			}
		})
	}
}

// A pending tree that cannot be set aside (its disk read-only or full) is
// removed at once, as before; one that cannot be removed either stays,
// closed, its place kept in the record, and the log says so.
func TestAPendingTreeThatCannotBeSetAside(t *testing.T) {
	f := withAccess(t, map[string]os.FileMode{"": 0o755})
	tree := filepath.Join(filepath.Dir(f.kb), "half", "kb")
	write(t, filepath.Join(tree, "d000", "db.db"), "")
	was := readAccess(t, f.base)
	was.Pending = tree
	if err := config.SaveIndexAccess(f.base, was); err != nil {
		t.Fatal(err)
	}
	renameTree = func(p, q string) error { return &os.LinkError{Op: "rename", Old: p, New: q, Err: syscall.EROFS} }
	t.Cleanup(func() { renameTree = os.Rename })
	removeWhole = func(p string) error { return &os.PathError{Op: "unlinkat", Path: p, Err: syscall.EROFS} }
	t.Cleanup(func() { removeWhole = rmTree })
	g := f.again()
	g.ix.removals.wg.Wait()
	if !exists(tree) || readAccess(t, f.base).Pending != tree {
		t.Fatalf("refused both, the tree is there %v, the record's place %q", exists(tree), readAccess(t, f.base).Pending)
	}
	if st, _ := os.Stat(tree); st.Mode().Perm() != 0o700 {
		t.Errorf("the tree left is not closed: %v", st.Mode())
	}
	for _, line := range []string{"an index a stop cut off at " + tree + " could not be set aside, so it is removed now", "an index a stop cut off could not be removed, and is closed to other accounts"} {
		if !strings.Contains(g.logText(), line) {
			t.Errorf("the log has not %q:\n%s", line, g.logText())
		}
	}
	removeWhole = rmTree
	h := f.again()
	h.ix.removals.wg.Wait()
	if exists(tree) || readAccess(t, f.base).Pending != "" {
		t.Errorf("refused the rename only, the tree is there %v, the record's place %q", exists(tree), readAccess(t, f.base).Pending)
	}
	if !strings.Contains(h.logText(), "removed an index a stop cut off at "+tree) {
		t.Errorf("the log:\n%s", h.logText())
	}
}

// numberFromOne makes ix's next job its first, numbered 1, as every start's
// was before starts began their ids at a random place: a test whose job
// builds in the name an earlier start's copy took.
func numberFromOne(ix *Indexer) {
	ix.mu.Lock()
	ix.seq, ix.jobsBefore = 0, 0
	ix.mu.Unlock()
}
