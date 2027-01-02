package pagesrest

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/extract"
	"github.com/parallelworks/activate-studio/server-go/internal/extract/pagesread"
	"github.com/parallelworks/activate-studio/server-go/internal/unread"
)

// bed is a Reader whose batches are a stand-in: each file has its pages
// left, a batch takes up to batch of them.
type bed struct {
	t             *testing.T
	r             *Reader
	mu            sync.Mutex
	left          map[string]int
	order         []string // the files in the order their batches ran
	tried         map[string][]int
	hold          chan struct{} // where set, a batch waits for a value on it (or its end)
	battery, busy atomic.Bool
	reindexed     []string
	retry         map[string][]int // failed pages a press reads again
}

func newBed(t *testing.T, state string) *bed {
	b := &bed{t: t, left: map[string]int{}, tried: map[string][]int{}, retry: map[string][]int{}}
	b.r = New(Options{
		State:        state,
		OnBattery:    b.battery.Load,
		BatteryEvery: 10 * time.Millisecond,
		Wait:         20 * time.Millisecond,
		Places: func(library, rel string) (Place, error) {
			if library == "gone" {
				return Place{}, errors.New("no such library")
			}
			return Place{
				Rest: func(ctx context.Context, o extract.RestOptions) (extract.RestResult, error) {
					return b.batch(ctx, rel, o)
				},
				Busy:   b.busy.Load,
				Folder: library + "/" + filepath.Dir(rel),
				Reindex: func(_ context.Context, rel string) error {
					b.mu.Lock()
					b.reindexed = append(b.reindexed, rel)
					b.mu.Unlock()
					return nil
				},
			}, nil
		},
	})
	return b
}

func (b *bed) batch(ctx context.Context, rel string, o extract.RestOptions) (extract.RestResult, error) {
	b.mu.Lock()
	b.order = append(b.order, rel)
	b.tried[rel] = slices.Clone(o.Tried)
	hold := b.hold
	b.mu.Unlock()
	if hold != nil {
		select {
		case <-hold:
		case <-ctx.Done():
			return extract.RestResult{}, ctx.Err()
		}
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	var res extract.RestResult
	if o.Failed {
		for _, p := range b.retry[rel] {
			if !slices.Contains(o.Tried, p) {
				// A failed page read again, that fails again.
				res.Retried, res.FailedNow = append(res.Retried, p), append(res.FailedNow, p)
				break
			}
		}
	}
	n := min(b.left[rel], 8)
	b.left[rel] -= n
	res.Read, res.Left, res.Written = n, b.left[rel], n > 0 || len(res.Retried) > 0
	res.OCRTime = time.Duration(n) * time.Second
	return res, nil
}

func (b *bed) run() (stop func()) {
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { b.r.Run(ctx); close(done) }()
	return func() { cancel(); <-done }
}

func (b *bed) ran() []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return slices.Clone(b.order)
}

// until waits for ok, at most five seconds.
func until(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
		if ok() {
			return
		}
	}
	t.Fatalf("waited for %s", what)
}

// TestAnAttachedFileGoesFirst: an attached file before a person's, a
// person's before a library's, and in the order asked within each.
func TestAnAttachedFileGoesFirst(t *testing.T) {
	b := newBed(t, "")
	for _, f := range []string{"lib1.pdf", "lib2.pdf", "one.pdf", "att.pdf"} {
		b.left[f] = 3
	}
	t0 := time.Now()
	b.r.Add(Ask{Library: "a", Path: "lib1.pdf", Why: Library, At: t0})
	b.r.Add(Ask{Library: "a", Path: "one.pdf", Why: OneFile, At: t0.Add(time.Second)})
	b.r.Add(Ask{Library: "a", Path: "lib2.pdf", Why: Library, At: t0.Add(2 * time.Second)})
	b.r.Add(Ask{Library: "a", Path: "att.pdf", Why: Attached, At: t0.Add(3 * time.Second)})
	// lib2 asked again as a person's file goes before lib1.
	b.r.Add(Ask{Library: "a", Path: "lib2.pdf", Why: OneFile})
	stop := b.run()
	defer stop()
	until(t, "four files", func() bool { return len(b.r.Status().Asks) == 0 })
	if got, want := b.ran(), []string{"att.pdf", "one.pdf", "lib2.pdf", "lib1.pdf"}; !slices.Equal(got, want) {
		t.Errorf("read %q, want %q", got, want)
	}
}

// TestOneChatWaitsForThreeFilesAtMost: the fourth file of a chat is
// refused, a file asked again is not counted twice, another chat has its
// own three.
func TestOneChatWaitsForThreeFilesAtMost(t *testing.T) {
	b := newBed(t, "")
	for i, f := range []string{"1.pdf", "2.pdf", "3.pdf"} {
		if err := b.r.Add(Ask{Library: "a", Path: f, Chat: "c1", Why: OneFile}); err != nil {
			t.Fatalf("%d: %v", i, err)
		}
	}
	if err := b.r.Add(Ask{Library: "a", Path: "1.pdf", Chat: "c1", Why: Attached}); err != nil {
		t.Errorf("asked again: %v", err)
	}
	if err := b.r.Add(Ask{Library: "a", Path: "4.pdf", Chat: "c1", Why: OneFile}); !errors.Is(err, ErrTooMany) {
		t.Errorf("a fourth: %v", err)
	}
	if err := b.r.Add(Ask{Library: "a", Path: "4.pdf", Chat: "c2", Why: OneFile}); err != nil {
		t.Errorf("another chat: %v", err)
	}
	if n := b.r.OfChat("c1"); n != 3 {
		t.Errorf("c1 has %d", n)
	}
	// Once one is read, the chat may ask another.
	b.r.Stop("a", "2.pdf")
	if err := b.r.Add(Ask{Library: "a", Path: "4.pdf", Chat: "c1", Why: OneFile}); err != nil {
		t.Errorf("after one ended: %v", err)
	}
}

// TestAFileIsReadInBatchesToTheEnd: 30 pages in batches of 8, the pace
// learnt, the folder indexed again at most once a minute (here 150 ms)
// and once after the end.
func TestAFileIsReadInBatchesToTheEnd(t *testing.T) {
	b := newBed(t, "")
	b.r.o.IndexEvery = 150 * time.Millisecond
	b.left["d/long.pdf"] = 30
	b.r.Add(Ask{Library: "a", Path: "d/long.pdf", Why: OneFile})
	start := time.Now()
	stop := b.run()
	defer stop()
	until(t, "the end", func() bool { return len(b.r.Status().Asks) == 0 })
	if n := len(b.ran()); n != 4 {
		t.Errorf("%d batches", n)
	}
	until(t, "the index after the end", func() bool {
		b.mu.Lock()
		defer b.mu.Unlock()
		return len(b.reindexed) >= 2
	})
	took := time.Since(start)
	b.mu.Lock()
	n := len(b.reindexed)
	b.mu.Unlock()
	if most := int(took/b.r.o.IndexEvery) + 1; n > most {
		t.Errorf("indexed %d times in %v", n, took)
	}
	if s := b.r.Status(); s.SecondsPerPage != 1 {
		t.Errorf("pace %v", s.SecondsPerPage)
	}
	if e := b.r.Estimate(60); e != time.Minute {
		t.Errorf("estimate %v", e)
	}
}

// TestTheReaderWaitsOnTheBatteryAndWhileTheLibraryBuilds: it says why it
// waits, reads nothing meanwhile, and goes on when they end; a batch
// begun when they start ends, and is read again.
func TestTheReaderWaitsOnTheBatteryAndWhileTheLibraryBuilds(t *testing.T) {
	b := newBed(t, "")
	b.left["x.pdf"] = 20
	b.battery.Store(true)
	b.r.Add(Ask{Library: "a", Path: "x.pdf", Why: OneFile})
	stop := b.run()
	defer stop()
	until(t, "battery", func() bool { return b.r.Status().Waiting == "battery" })
	time.Sleep(60 * time.Millisecond)
	if len(b.ran()) != 0 {
		t.Fatal("read on the battery")
	}
	b.busy.Store(true)
	b.battery.Store(false)
	until(t, "building", func() bool { return b.r.Status().Waiting == "building" })
	if len(b.ran()) != 0 {
		t.Fatal("read while the library builds")
	}
	// A batch under way when the battery begins ends unwritten.
	b.mu.Lock()
	b.hold = make(chan struct{})
	b.mu.Unlock()
	b.busy.Store(false)
	until(t, "a batch", func() bool { return len(b.ran()) == 1 })
	b.battery.Store(true)
	until(t, "battery again", func() bool { return b.r.Status().Waiting == "battery" })
	b.mu.Lock()
	if b.left["x.pdf"] != 20 {
		t.Errorf("the batch stopped by the battery read %d pages", 20-b.left["x.pdf"])
	}
	b.hold = nil
	b.mu.Unlock()
	b.battery.Store(false)
	until(t, "the end", func() bool { return len(b.r.Status().Asks) == 0 })
	if got := b.ran(); len(got) != 1+3 {
		t.Errorf("batches %q", got)
	}
}

// TestWhatIsAskedOutlastsARestart: the asks, the pages a press tried, and
// the pace are read back by a new Reader; a Stop keeps what was read.
func TestWhatIsAskedOutlastsARestart(t *testing.T) {
	state := filepath.Join(t.TempDir(), "pages-read.json")
	b := newBed(t, state)
	b.left["x.pdf"], b.left["y.pdf"] = 16, 40
	b.retry["x.pdf"] = []int{3, 9}
	b.r.Add(Ask{Library: "a", Path: "x.pdf", Why: OneFile, Failed: true})
	b.r.Add(Ask{Library: "a", Path: "y.pdf", Why: Library})
	b.r.o.Batch = 8
	// One batch of x, then the Studio stops while the second is read.
	b.hold = make(chan struct{})
	stop := b.run()
	until(t, "the first batch", func() bool { return len(b.ran()) == 1 })
	b.hold <- struct{}{}
	until(t, "the second batch", func() bool { return len(b.ran()) == 2 })
	if a, _, _ := b.r.Of("a", "x.pdf"); !slices.Equal(a.Tried, []int{3}) {
		t.Fatalf("after the first batch %+v", a)
	}
	stop()

	c := newBed(t, state)
	c.left, c.retry = b.left, b.retry
	a, _, ok := c.r.Of("a", "x.pdf")
	if !ok || !slices.Equal(a.Tried, []int{3}) || !slices.Equal(a.Retried, []int{3}) || !a.Failed {
		t.Fatalf("after a restart %+v %v", a, ok)
	}
	if _, _, ok := c.r.Of("a", "y.pdf"); !ok {
		t.Fatal("y lost")
	}
	if c.r.Status().SecondsPerPage != 1 {
		t.Errorf("pace lost: %+v", c.r.Status())
	}
	c.hold = make(chan struct{})
	stop = c.run()
	c.hold <- struct{}{} // x's last batch
	until(t, "x read", func() bool { _, _, ok := c.r.Of("a", "x.pdf"); return !ok })
	// The press tried 3 before the stop; x's last batch was not to try it.
	c.mu.Lock()
	if got := c.tried["x.pdf"]; !slices.Equal(got, []int{3}) {
		t.Errorf("tried %v", got)
	}
	c.mu.Unlock()
	// Stop y under way: it is asked no more, and nothing more is read.
	until(t, "y under way", func() bool { _, reading, _ := c.r.Of("a", "y.pdf"); return reading })
	if !c.r.Stop("a", "y.pdf") {
		t.Fatal("stop")
	}
	n := len(c.ran())
	time.Sleep(60 * time.Millisecond)
	if len(c.ran()) != n || len(c.r.Status().Asks) != 0 {
		t.Errorf("read after a stop: %q", c.ran())
	}
	stop()
	if d := New(Options{State: state}); len(d.Status().Asks) != 0 {
		t.Errorf("a stopped file came back: %+v", d.Status().Asks)
	}
}

// TestAFileOfALibraryGoneIsLeft: an ask whose library is no longer here
// is taken out and the reader goes on.
func TestAFileOfALibraryGoneIsLeft(t *testing.T) {
	b := newBed(t, "")
	b.left["x.pdf"] = 3
	b.r.Add(Ask{Library: "gone", Path: "y.pdf", Why: Attached})
	b.r.Add(Ask{Library: "a", Path: "x.pdf", Why: Library})
	stop := b.run()
	defer stop()
	until(t, "x", func() bool { return len(b.r.Status().Asks) == 0 })
	if got := b.ran(); !slices.Equal(got, []string{"x.pdf"}) {
		t.Errorf("read %q", got)
	}
}

// TestStopLibraryLeavesAPersonsFile: a library's Stop takes out its files
// asked as the library's, not a file a person or a chat asked.
func TestStopLibraryLeavesAPersonsFile(t *testing.T) {
	b := newBed(t, "")
	b.r.Add(Ask{Library: "a", Path: "1.pdf", Why: Library})
	b.r.Add(Ask{Library: "a", Path: "2.pdf", Why: OneFile})
	b.r.Add(Ask{Library: "b", Path: "3.pdf", Why: Library})
	if n := b.r.StopLibrary("a"); n != 1 {
		t.Errorf("stopped %d", n)
	}
	var left []string
	for _, a := range b.r.Status().Asks {
		left = append(left, a.Library+":"+a.Path)
	}
	if !slices.Equal(left, []string{"a:2.pdf", "b:3.pdf"}) {
		t.Errorf("left %q", left)
	}
}

// TestAnAskEndsAndSaysWhy: a file that changed since it was read ends its
// ask and says so; batches that end with no answer are tried again, and
// the third in a row ends the ask; a press whose pages fail again says
// how many; the endings outlast a restart.
func TestAnAskEndsAndSaysWhy(t *testing.T) {
	state := filepath.Join(t.TempDir(), "pages-read.json")
	r := New(Options{State: state, Wait: 5 * time.Millisecond})
	var calls, stuck atomic.Int32
	answers := map[string]func() (extract.RestResult, error){
		"changed.pdf": func() (extract.RestResult, error) { return extract.RestResult{}, extract.ErrRestStale },
		"broken.pdf": func() (extract.RestResult, error) {
			calls.Add(1)
			return extract.RestResult{}, errors.New("exit status 2: /home/someone/notes/broken.pdf")
		},
		"gone.pdf": func() (extract.RestResult, error) {
			return extract.RestResult{}, &fs.PathError{Op: "stat", Path: "/home/someone/notes/gone.pdf", Err: fs.ErrNotExist}
		},
		"stuck.pdf": func() (extract.RestResult, error) {
			stuck.Add(1)
			return extract.RestResult{Left: 8}, extract.ErrRestNoProgress
		},
		"again.pdf": func() (extract.RestResult, error) {
			rec := pagesread.Build(40, map[int]pagesread.Why{7: pagesread.Failed, 9: pagesread.Failed})
			return extract.RestResult{Pages: rec, Failed: 2, Written: true, Retried: []int{7, 9}}, nil
		},
	}
	// Pages that fail for the first time on a press are not read again by
	// its next batch, and did not fail again.
	var freshTried []int
	fresh := func(o extract.RestOptions) (extract.RestResult, error) {
		if len(freshTried) == 0 {
			freshTried = []int{0}
			rec := pagesread.Build(40, map[int]pagesread.Why{30: pagesread.Failed, 31: pagesread.PageLimit})
			return extract.RestResult{Pages: rec, Failed: 1, Written: true, FailedNow: []int{30}, Left: 1}, nil
		}
		freshTried = o.Tried
		rec := pagesread.Build(40, map[int]pagesread.Why{30: pagesread.Failed})
		return extract.RestResult{Pages: rec, Read: 1, Written: true}, nil
	}
	r.o.Places = func(library, rel string) (Place, error) {
		return Place{Rest: func(_ context.Context, o extract.RestOptions) (extract.RestResult, error) {
			if rel == "fresh.pdf" {
				return fresh(o)
			}
			return answers[rel]()
		}}, nil
	}
	r.Add(Ask{Library: "a", Path: "changed.pdf", Why: OneFile})
	r.Add(Ask{Library: "a", Path: "broken.pdf", Why: OneFile})
	r.Add(Ask{Library: "a", Path: "again.pdf", Why: OneFile, Failed: true})
	r.Add(Ask{Library: "a", Path: "stuck.pdf", Why: OneFile})
	r.Add(Ask{Library: "a", Path: "gone.pdf", Why: OneFile})
	r.Add(Ask{Library: "a", Path: "fresh.pdf", Why: OneFile, Failed: true})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { r.Run(ctx); close(done) }()
	until(t, "six endings", func() bool { return len(r.Status().Asks) == 0 })
	cancel()
	<-done
	if calls.Load() != mostTries {
		t.Errorf("broken.pdf was tried %d times", calls.Load())
	}
	// A batch from which nothing was learnt is not asked again.
	if stuck.Load() != 1 {
		t.Errorf("stuck.pdf was tried %d times", stuck.Load())
	}
	d := New(Options{State: state})
	for path, want := range map[string]string{"changed.pdf": EndedChanged, "broken.pdf": EndedFailed, "gone.pdf": EndedFailed + ": the file is no longer there", "again.pdf": EndedFailedPages, "stuck.pdf": EndedNoProgress, "fresh.pdf": EndedFailedPages} {
		if e, ok := d.EndedOf("a", path); !ok || e.Why != want {
			t.Errorf("%s ended %+v, want %q", path, e, want)
		}
	}
	if e, _ := d.EndedOf("a", "again.pdf"); e.Failed != 2 || e.Again != 2 {
		t.Errorf("failed again %+v", e)
	}
	if e, _ := d.EndedOf("a", "fresh.pdf"); e.Failed != 1 || e.Again != 0 || !slices.Equal(freshTried, []int{30}) {
		t.Errorf("failed for the first time %+v, tried %v", e, freshTried)
	}
}

// TestADamagedAsksFileIsKeptAside: an asks file that is not one is not
// written over: it is moved aside (internal/unread) before the first
// write, which then holds what was asked since.
func TestADamagedAsksFileIsKeptAside(t *testing.T) {
	base := t.TempDir()
	state := filepath.Join(base, "pages-read.json")
	if err := os.WriteFile(state, []byte("{not the asks"), 0o600); err != nil {
		t.Fatal(err)
	}
	r := New(Options{State: state, IndexBase: base})
	if len(r.Status().Asks) != 0 {
		t.Fatal("asks from a damaged file")
	}
	if err := r.Add(Ask{Library: "a", Path: "scan.pdf", Why: OneFile}); err != nil {
		t.Fatal(err)
	}
	kept, _ := filepath.Glob(filepath.Join(base, unread.Dir, "*"))
	if len(kept) != 1 {
		t.Fatalf("kept aside: %q", kept)
	}
	if b, _ := os.ReadFile(kept[0]); string(b) != "{not the asks" {
		t.Errorf("kept %q", b)
	}
	if d := New(Options{State: state, IndexBase: base}); len(d.Status().Asks) != 1 {
		t.Errorf("after: %+v", d.Status().Asks)
	}
}

// TestAStopWhileTheFileIsFoundIsKept: a Stop that comes after the reader
// took a file and before its batch began (while its place is found)
// reads nothing of it.
func TestAStopWhileTheFileIsFoundIsKept(t *testing.T) {
	r := New(Options{State: filepath.Join(t.TempDir(), "pages-read.json"), Wait: 5 * time.Millisecond})
	finding := make(chan struct{})
	found := make(chan struct{})
	var batches atomic.Int32
	r.o.Places = func(library, rel string) (Place, error) {
		close(finding)
		<-found
		return Place{Rest: func(context.Context, extract.RestOptions) (extract.RestResult, error) {
			batches.Add(1)
			return extract.RestResult{Read: 8, Left: 8, Written: true}, nil
		}}, nil
	}
	r.Add(Ask{Library: "a", Path: "scan.pdf", Why: OneFile})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { r.Run(ctx); close(done) }()
	<-finding
	if !r.Stop("a", "scan.pdf") {
		t.Fatal("not stopped")
	}
	close(found)
	until(t, "the reader idle", func() bool { st := r.Status(); return st.Now == nil && len(st.Asks) == 0 })
	time.Sleep(20 * time.Millisecond)
	cancel()
	<-done
	if n := batches.Load(); n != 0 {
		t.Errorf("%d batches read for a file nobody asks for", n)
	}
}

// TestTheEndOfAChatsAskIsToldOnce: an ask from a chat that ends is told
// with its chat, its person and the pages it read; until the note is
// there it is told again, also after a restart, and never after, and the
// chat's number of notes rises; a Stop of one is told as stopped, with
// what it read.
func TestTheEndOfAChatsAskIsToldOnce(t *testing.T) {
	state := filepath.Join(t.TempDir(), "pages-read.json")
	var mu sync.Mutex
	var told []Ending
	var dones []func()
	takes := false
	hear := func(e Ending, done func()) bool {
		mu.Lock()
		defer mu.Unlock()
		if !takes {
			return false
		}
		told, dones = append(told, e), append(dones, done)
		return true
	}
	toldOf := func() []Ending { mu.Lock(); defer mu.Unlock(); return slices.Clone(told) }
	b := newBed(t, state)
	b.r.o.OnEnd = hear
	b.left["x.pdf"] = 12
	b.r.Add(Ask{Library: "a", Path: "x.pdf", Why: OneFile, Chat: "c1", By: "u1"})
	stop := b.run()
	until(t, "the end", func() bool { return len(b.r.Status().Asks) == 0 })
	// Nobody takes it yet: it is told once somebody does.
	mu.Lock()
	takes = true
	mu.Unlock()
	b.r.poke()
	until(t, "told", func() bool { return len(toldOf()) == 1 })
	stop()
	if e := toldOf()[0]; e.Chat != "c1" || e.By != "u1" || e.Read != 12 || e.Why != EndedWhole || e.Noted {
		t.Fatalf("told %+v", e)
	}

	// A restart before the note is there: told again.
	c := newBed(t, state)
	c.r.o.OnEnd = hear
	c.r.tell()
	if n := len(toldOf()); n != 2 {
		t.Fatalf("told %d times after a restart", n)
	}
	mu.Lock()
	dones[1]()
	dones[1]()
	mu.Unlock()
	// The chat's number of notes rises once, for its person only.
	if c.r.NotedIn("c1", "u1") != 1 || c.r.NotedIn("c1", "u2") != 0 || c.r.NotedIn("c2", "u1") != 0 {
		t.Errorf("noted %d %d %d", c.r.NotedIn("c1", "u1"), c.r.NotedIn("c1", "u2"), c.r.NotedIn("c2", "u1"))
	}
	// Once it is there, never again.
	d := newBed(t, state)
	d.r.o.OnEnd = hear
	d.r.tell()
	if n := len(toldOf()); n != 2 {
		t.Fatalf("told %d times after the note", n)
	}

	// A Stop of a chat's ask, after a batch.
	d.left["y.pdf"] = 20
	d.hold = make(chan struct{})
	d.r.Add(Ask{Library: "a", Path: "y.pdf", Why: OneFile, Chat: "c2", By: "u1"})
	stop = d.run()
	d.hold <- struct{}{}
	until(t, "the second batch", func() bool { return len(d.ran()) == 2 })
	d.r.Stop("a", "y.pdf")
	until(t, "the stop told", func() bool { return len(toldOf()) == 3 })
	stop()
	if e := toldOf()[2]; e.Chat != "c2" || e.Why != EndedStopped || e.Read != 8 {
		t.Errorf("a stop told %+v", e)
	}
	// A file's button asks from no chat: nothing is told of its Stop.
	d.r.Add(Ask{Library: "a", Path: "z.pdf", Why: OneFile})
	d.r.Stop("a", "z.pdf")
	if d.r.tell(); len(toldOf()) != 3 {
		t.Errorf("told %d times", len(toldOf()))
	}
}
