package transfers

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/apierr"
	"github.com/parallelworks/activate-studio/server-go/internal/remote"
)

// flakyFS is a folder on this computer whose staging folders cannot be
// removed while refuse is set, as a computer that does not answer.
type flakyFS struct {
	*LocalFS
	refuse atomic.Bool
	mkdir  func(rel string)
	// mkErr: a staging folder is not made, as by a computer that refused
	// or did not answer.
	mkErr error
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
	if f.mkErr != nil && strings.HasPrefix(baseName(rel), stagingPrefix) && !strings.HasPrefix(baseName(rel), stagingPrefix+"probe-") {
		return f.mkErr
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

// A library missing from lists that were not all read may still be there:
// its record waits, and is not taken for one whose location was removed.
// Once the lists read and it is not there, it is.
func TestALibraryMissingFromAListNotReadWaits(t *testing.T) {
	r, f, dst := leftRig(t)
	f.refuse.Store(true)
	tr := r.copyToShare()
	stage := filepath.Join(dst, stagingPrefix+tr.ID)
	read := false
	r.s.d.LibrariesRead = func(Viewer) bool { return read }
	r.more = nil
	r.s.sweepLeft(context.Background(), "", false)
	if got, _ := r.s.Get(single, tr.ID); got.Left == nil || got.Left.Moved {
		t.Fatalf("with the lists not read: %+v", got.Left)
	}
	// There, and not reachable now: it waits too.
	r.more = []LibraryLoc{{ID: "share", Label: "Lab share", Why: "the library's folder on its host is not known"}}
	r.s.sweepLeft(context.Background(), "", false)
	if got, _ := r.s.Get(single, tr.ID); got.Left == nil || got.Left.Moved {
		t.Fatalf("not reachable now: %+v", got.Left)
	}
	read = true
	r.more = nil
	r.s.sweepLeft(context.Background(), "", false)
	if got, _ := r.s.Get(single, tr.ID); got.Left == nil || !got.Left.Moved {
		t.Fatalf("gone from lists that read: %+v", got.Left)
	}
	if _, err := os.Stat(stage); err != nil {
		t.Fatal("the folder was removed")
	}
}

// openOnlyStub is the rig's runner, with OpenOnly: while open is not set
// nothing is open there, so a call over what is open finds nothing.
type openOnlyStub struct {
	*localRunner
	open  atomic.Bool
	tried atomic.Int32
}

func (o *openOnlyStub) OpenOnly(notOpen *atomic.Bool) Runner {
	return openOnlyCalls{o, notOpen}
}

type openOnlyCalls struct {
	o       *openOnlyStub
	notOpen *atomic.Bool
}

func (c openOnlyCalls) RunOnce(ctx context.Context, site, key string, argv []string, timeout time.Duration, input io.Reader) (remote.Result, error) {
	c.o.tried.Add(1)
	if !c.o.open.Load() {
		c.notOpen.Store(true)
		return remote.Result{}, remote.ErrNotOpen
	}
	return c.o.localRunner.RunOnce(ctx, site, key, argv, timeout, input)
}

func (c openOnlyCalls) Command(site, key string, argv []string) (Cmd, error) {
	c.notOpen.Store(true)
	return nil, remote.ErrNotOpen
}

// A cluster's staging folder is tried with no list of clusters asked for
// (the platform lists only those that are on, and asking is a call with
// the person's key): not where no session is open, nor taken for a
// cluster gone; over one open, it goes.
func TestAClusterFolderAsksForNoList(t *testing.T) {
	r := newRig(t)
	stub := &openOnlyStub{localRunner: r.runner}
	r.s.d.Runner = stub
	asked := 0
	r.s.d.Clusters = func(context.Context, Viewer) ([]string, error) { asked++; return nil, nil }
	key := "k-1"
	r.s.viewerFor = func(owner string) Viewer { return Viewer{ID: owner, Key: key} }
	stage := filepath.Join(t.TempDir(), stagingPrefix+"job-c")
	os.MkdirAll(filepath.Join(stage, "half"), 0o755)
	r.s.left.add(leftRec{ID: "job-c", Location: KindCluster + ":gpu-x", Label: "gpu-x", Address: "remote|gpu-x|/",
		Path: strings.TrimPrefix(filepath.ToSlash(stage), "/"), Shown: stage, Made: iso(time.Now())})
	// The owner has no key now: nothing is tried.
	key = ""
	r.s.sweepLeft(context.Background(), "", false)
	if stub.tried.Load() != 0 {
		t.Fatalf("tried with no key: %d", stub.tried.Load())
	}
	key = "k-1"
	r.s.sweepLeft(context.Background(), "", false)
	rec, ok := r.s.left.get("job-c")
	if !ok || rec.Moved != "" || rec.Tries != 0 || stub.tried.Load() == 0 {
		t.Fatalf("with nothing open: %+v, %d tries over what is open", rec, stub.tried.Load())
	}
	if _, err := os.Stat(stage); err != nil {
		t.Fatal(err)
	}
	stub.open.Store(true)
	r.s.sweepLeft(context.Background(), "", false)
	if r.s.left.any("") {
		t.Fatalf("over a session open: %+v", r.s.left.all())
	}
	gone(t, stage)
	if asked != 0 {
		t.Fatalf("the list of clusters was asked for %d times", asked)
	}
}

// A staging folder that could not be made is tried only over what is
// open: where that confirms it is not there, the record goes; where it
// cannot, the record stays and the page says the folder may be there.
func TestAFolderNotMadeIsTriedOnlyOverWhatIsOpen(t *testing.T) {
	r, f, dst := leftRig(t)
	f.mkErr = apierr.New(502, "Lab share did not answer")
	tr := r.copyToShare()
	if tr.State != StateFailed || !strings.Contains(tr.Error, "could not be made") {
		t.Fatalf("%s %s", tr.State, tr.Error)
	}
	if tr.Left != nil || r.s.left.any("") {
		t.Fatalf("a folder not there is left: %+v %s", tr.Left, r.leftFile())
	}
	f.refuse.Store(true)
	tr = r.copyToShare()
	stage := filepath.Join(dst, stagingPrefix+tr.ID)
	if tr.State != StateFailed || tr.Left == nil || !tr.Left.Maybe || tr.Left.Path != stage {
		t.Fatalf("%s %s, left %+v", tr.State, tr.Error, tr.Left)
	}
	f.refuse.Store(false)
	r.s.sweepLeft(context.Background(), "", false)
	if got, _ := r.s.Get(single, tr.ID); got.Left != nil {
		t.Fatalf("once a try confirmed it is not there: %+v", got.Left)
	}
}

// An rclone remote that answered it would not make the staging folder
// (access denied) made nothing: no record, nothing on the page. One that
// did not answer (a connection fault) may have it: the record stays as
// maybe there, with nothing removed.
func TestAnRcloneRemoteThatWouldNotMakeItLeavesNoRecord(t *testing.T) {
	for _, c := range []struct {
		says  string
		maybe bool
	}{{"7:AccessDenied: access denied", false}, {"1:couldn't connect: dial tcp 192.0.2.1:443: i/o timeout", true}} {
		t.Run(c.says, func(t *testing.T) {
			r, _, _ := rcloneRig(t)
			os.WriteFile(filepath.Join(r.home, "Downloads", "notes.txt"), []byte("notes"), 0o644)
			t.Setenv("FAKE_RCLONE_MKDIR_SAYS", c.says)
			tr := r.run(single, req(ActionCopy, "computer:Downloads", []string{"notes.txt"}, "rclone:a", ""))
			if tr.State != StateFailed || !strings.Contains(tr.Error, "could not be made") {
				t.Fatalf("%s %s", tr.State, tr.Error)
			}
			if c.maybe {
				if tr.Left == nil || !tr.Left.Maybe {
					t.Fatalf("no answer: %+v", tr.Left)
				}
				return
			}
			if tr.Left != nil || r.s.left.any("") {
				t.Fatalf("an answer that it made nothing left %+v %s", tr.Left, r.leftFile())
			}
		})
	}
}

// A record whose transfer is past what the page keeps (KeepFinishedFor,
// from when the folder was made) goes, whatever its kind, with one line
// logged and nothing removed: a cluster that is gone for good leaves no
// record for ever.
func TestARecordPastWhatIsKeptGoes(t *testing.T) {
	r := newRig(t)
	stage := filepath.Join(t.TempDir(), stagingPrefix+"job-old")
	os.MkdirAll(stage, 0o755)
	made := time.Now()
	r.s.left.add(leftRec{ID: "job-old", Location: KindCluster + ":gone-for-good", Label: "gone-for-good", Address: "remote|gone-for-good|/",
		Path: strings.TrimPrefix(filepath.ToSlash(stage), "/"), Shown: stage, Made: iso(made)})
	r.s.now = func() time.Time { return made.Add(KeepFinishedFor - time.Hour) }
	r.s.sweepLeft(context.Background(), "", false)
	if !r.s.left.any("") {
		t.Fatal("went before KeepFinishedFor")
	}
	r.s.now = func() time.Time { return made.Add(KeepFinishedFor + time.Hour) }
	r.s.sweepLeft(context.Background(), "", false)
	if r.s.left.any("") {
		t.Fatal("stayed past KeepFinishedFor")
	}
	if _, err := os.Stat(stage); err != nil {
		t.Fatal("the folder was removed")
	}
}
