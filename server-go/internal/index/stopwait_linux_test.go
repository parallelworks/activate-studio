package index

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/app"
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
	g.ix.removals.between = func() {
		if n++; n == 10 {
			close(held)
			<-release
		}
	}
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
