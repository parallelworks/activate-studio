package transfers

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/apierr"
)

// flakyFS is a folder on this computer whose staging folders cannot be
// removed while refuse is set, as a computer that does not answer.
type flakyFS struct {
	*LocalFS
	refuse atomic.Bool
	mkdir  func(rel string)
}

func (f *flakyFS) RemoveStaging(ctx context.Context, rel string) error {
	if f.refuse.Load() {
		return apierr.New(502, "Lab share did not answer")
	}
	return f.LocalFS.RemoveStaging(ctx, rel)
}

func (f *flakyFS) Mkdir(ctx context.Context, rel string) error {
	if f.mkdir != nil {
		f.mkdir(rel)
	}
	return f.LocalFS.Mkdir(ctx, rel)
}

func (f *flakyFS) overOpen(bool, *atomic.Bool) FS { return f }

// leftRig is the rig with a library Lab share, at dst, written through a
// flakyFS, and a file in Downloads to copy there.
func leftRig(t *testing.T) (*rig, *flakyFS, string) {
	r := newRig(t)
	dst := filepath.Join(r.dir, "share")
	os.MkdirAll(dst, 0o755)
	f := &flakyFS{LocalFS: &LocalFS{Dir: dst}}
	r.more = []LibraryLoc{{ID: "share", Label: "Lab share", Writable: true, FS: f}}
	os.WriteFile(filepath.Join(r.home, "Downloads", "notes.txt"), []byte("notes"), 0o644)
	was := leftContactRest
	leftContactRest = 0
	t.Cleanup(func() { leftContactRest = was })
	return r, f, dst
}

func (r *rig) copyToShare() Transfer {
	r.t.Helper()
	q := req(ActionCopy, "computer:Downloads", []string{"notes.txt"}, "library:share", "")
	q.Options.Mover = MoverCopy
	return r.run(single, q)
}

func (r *rig) leftFile() string {
	b, _ := os.ReadFile(filepath.Join(r.dir, "ix", "transfers", "left.json"))
	return string(b)
}

// A staging folder is recorded before it is made, and the record goes as
// the folder is removed at the transfer's end.
func TestAStagingFolderIsRecordedBeforeItIsMade(t *testing.T) {
	r, f, dst := leftRig(t)
	recorded := false
	f.mkdir = func(rel string) {
		if strings.HasPrefix(rel, stagingPrefix) {
			recorded = strings.Contains(r.leftFile(), `"path": "`+rel+`"`)
		}
	}
	tr := r.copyToShare()
	if tr.State != StateSucceeded || !recorded {
		t.Fatalf("%s %s; recorded before it was made: %v", tr.State, tr.Error, recorded)
	}
	if strings.Contains(r.leftFile(), tr.ID) || tr.Left != nil {
		t.Fatalf("the record stayed after the folder went: %s", r.leftFile())
	}
	noStaging(t, dst)
}

// A staging folder that could not be removed is shown on the transfer's
// page by its exact path, tried by the timer, and removed at the next
// contact with its location that goes through; the record goes with it.
func TestALeftStagingFolderIsShownAndRemovedLater(t *testing.T) {
	r, f, dst := leftRig(t)
	f.refuse.Store(true)
	tr := r.copyToShare()
	stage := filepath.Join(dst, stagingPrefix+tr.ID)
	if tr.State != StateSucceeded || tr.Left == nil || tr.Left.Path != stage || tr.Left.Location != "Lab share" {
		t.Fatalf("%s %s, left %+v", tr.State, tr.Error, tr.Left)
	}
	if _, err := os.Stat(stage); err != nil {
		t.Fatal(err)
	}
	if got := read(t, filepath.Join(dst, "notes.txt")); got != "notes" {
		t.Fatalf("landed: %q", got)
	}
	// The timer tries, and is told why not.
	r.s.sweepLeft(context.Background(), "", false)
	if got, _ := r.s.Get(single, tr.ID); got.Left == nil || !strings.Contains(got.Left.Said, "did not answer") {
		t.Fatalf("after the timer's try: %+v", got.Left)
	}
	f.refuse.Store(false)
	if _, err := r.s.Browse(context.Background(), single, "library:share", nil); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 200 && r.s.left.any(""); i++ {
		time.Sleep(10 * time.Millisecond)
	}
	if got, _ := r.s.Get(single, tr.ID); got.Left != nil {
		t.Fatalf("after the listing: %+v", got.Left)
	}
	gone(t, stage)
}

// A staging folder someone else removed lets its record go at the next
// try, which finds nothing there.
func TestAFolderSomeoneElseRemovedLetsItsRecordGo(t *testing.T) {
	r, f, dst := leftRig(t)
	f.refuse.Store(true)
	tr := r.copyToShare()
	os.RemoveAll(filepath.Join(dst, stagingPrefix+tr.ID))
	f.refuse.Store(false)
	r.s.sweepLeft(context.Background(), "", false)
	if r.s.left.any("") || strings.Contains(r.leftFile(), tr.ID) {
		t.Fatalf("the record stayed: %s", r.leftFile())
	}
}

// A location that now has another address removes nothing at it, says so
// on the page, and its record goes after a while, with one line logged.
func TestALocationThatMovedKeepsItsFolderAndIsForgotten(t *testing.T) {
	r, f, dst := leftRig(t)
	f.refuse.Store(true)
	tr := r.copyToShare()
	stage := filepath.Join(dst, stagingPrefix+tr.ID)
	other := filepath.Join(r.dir, "other-share")
	os.MkdirAll(filepath.Join(other, stagingPrefix+tr.ID), 0o755)
	r.more = []LibraryLoc{{ID: "share", Label: "Lab share", Writable: true, FS: &flakyFS{LocalFS: &LocalFS{Dir: other}}}}
	r.s.sweepLeft(context.Background(), "", false)
	if got, _ := r.s.Get(single, tr.ID); got.Left == nil || !got.Left.Moved {
		t.Fatalf("after the move: %+v", got.Left)
	}
	if _, err := os.Stat(filepath.Join(other, stagingPrefix+tr.ID)); err != nil {
		t.Fatal("a folder of that name at the new address was removed")
	}
	later := time.Now().Add(leftForget + time.Hour)
	r.s.now = func() time.Time { return later }
	r.s.sweepLeft(context.Background(), "", false)
	if r.s.left.any("") {
		t.Fatal("the record of a moved location stayed past leftForget")
	}
	if _, err := os.Stat(stage); err != nil {
		t.Fatal("the folder at the old address was removed")
	}
}

// A transfer that may still write in its staging folder keeps it, record
// and all.
func TestAHeldTransfersFolderIsNotRemoved(t *testing.T) {
	r, _, dst := leftRig(t)
	id := "held-one"
	stage := filepath.Join(dst, stagingPrefix+id)
	os.MkdirAll(stage, 0o755)
	r.s.store.mu.Lock()
	r.s.store.active[id] = &rec{Transfer: Transfer{ID: id, State: StateRunning}}
	r.s.store.mu.Unlock()
	l := r.s.findLoc(context.Background(), single, "library:share")
	r.s.recordStage(&rec{Transfer: Transfer{ID: id}, Stage: stagingPrefix + id}, l)
	r.s.sweepLeft(context.Background(), "", false)
	r.s.sweepLeft(context.Background(), "library:share", true)
	if _, err := os.Stat(stage); err != nil || !r.s.left.any("") {
		t.Fatalf("a running transfer's folder went: %v", err)
	}
}

// Two Studios write to one place: each removes only the staging folders
// it recorded, never another's, nor one it has no record of.
func TestTwoStudiosRemoveOnlyTheirOwnStagingFolders(t *testing.T) {
	a, fa, dst := leftRig(t)
	b := newRig(t)
	fb := &flakyFS{LocalFS: &LocalFS{Dir: dst}}
	b.more = []LibraryLoc{{ID: "share", Label: "Lab share", Writable: true, FS: fb}}
	os.WriteFile(filepath.Join(b.home, "Downloads", "notes.txt"), []byte("other notes"), 0o644)
	fa.refuse.Store(true)
	fb.refuse.Store(true)
	ta := a.copyToShare()
	os.MkdirAll(filepath.Join(dst, "b"), 0o755)
	q := req(ActionCopy, "computer:Downloads", []string{"notes.txt"}, "library:share", "b")
	q.Options.Mover = MoverCopy
	tb := b.run(single, q)
	stranger := filepath.Join(dst, stagingPrefix+"someone-else")
	os.MkdirAll(stranger, 0o755)
	fa.refuse.Store(false)
	a.s.sweepLeft(context.Background(), "", false)
	gone(t, filepath.Join(dst, stagingPrefix+ta.ID))
	for _, p := range []string{filepath.Join(dst, "b", stagingPrefix+tb.ID), stranger} {
		if _, err := os.Stat(p); err != nil {
			t.Fatalf("Studio A removed %s", p)
		}
	}
	fb.refuse.Store(false)
	b.s.sweepLeft(context.Background(), "", false)
	gone(t, filepath.Join(dst, "b", stagingPrefix+tb.ID))
	if _, err := os.Stat(stranger); err != nil {
		t.Fatal("a folder no Studio recorded was removed")
	}
}
