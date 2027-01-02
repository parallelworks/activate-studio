package index

import (
	"context"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/extract"
)

// A look over a cache counts its documents read in part for the card; a
// library with no cache counts nothing and claims nothing; one whose
// passes run while an entry waits for its record keeps the count it had.
func TestALookCountsTheDocumentsReadInPart(t *testing.T) {
	kb, cache := t.TempDir(), t.TempDir()
	os.WriteFile(filepath.Join(kb, "scan.pdf"), []byte("%PDF-1.4\n"), 0o644)
	time.Sleep(5 * time.Millisecond)
	p := extract.CacheFile(cache, "scan.pdf")
	os.WriteFile(p, []byte(extract.ProvenancePrefix+"0.10.0 --> <!-- studio pages 180, not read: 31-180 (page limit) -->\nwords\n"), 0o644)
	c, keep := LookPages(t.Context(), extract.NoteOptions{KBRoot: kb, CacheRoot: cache})
	if keep || c == nil || c.Documents != 1 || c.Pages != 150 || len(c.Files) != 1 || c.Files[0].Path != "scan.pdf" {
		t.Fatalf("%+v %v", c, keep)
	}
	if c, keep := LookPages(t.Context(), extract.NoteOptions{KBRoot: kb, CacheRoot: filepath.Join(cache, "gone")}); c != nil || keep {
		t.Errorf("no cache: %+v %v", c, keep)
	}
	// An entry from before the record, written after the last look, while
	// the passes run.
	time.Sleep(5 * time.Millisecond)
	os.WriteFile(filepath.Join(kb, "new.pdf"), []byte("%PDF-1.4\n"), 0o644)
	time.Sleep(5 * time.Millisecond)
	os.WriteFile(extract.CacheFile(cache, "new.pdf"), []byte(extract.ProvenancePrefix+"0.10.0 -->\nwords\n"), 0o644)
	if _, keep := LookPages(t.Context(), extract.NoteOptions{KBRoot: kb, CacheRoot: cache, Busy: func() bool { return true }}); !keep {
		t.Error("a look beside running passes gave a count")
	}
}

// Looks run one at a time, once the passes end, and an ask while one runs
// runs once after it.
func TestLooksWaitForThePassesAndRunOnce(t *testing.T) {
	every, poll := pagesLookEvery, pagesLookPoll
	pagesLookEvery, pagesLookPoll = 0, time.Millisecond
	t.Cleanup(func() { pagesLookEvery, pagesLookPoll = every, poll })
	var busy atomic.Bool
	busy.Store(true)
	var runs atomic.Int32
	release := make(chan struct{})
	var p PagesLook
	look := func(context.Context) {
		if runs.Add(1) == 1 {
			<-release
		}
	}
	p.Ask(t.Context(), busy.Load, look)
	time.Sleep(20 * time.Millisecond)
	if runs.Load() != 0 {
		t.Fatal("a look ran while the passes ran")
	}
	busy.Store(false)
	for runs.Load() == 0 {
		time.Sleep(time.Millisecond)
	}
	p.Ask(t.Context(), busy.Load, look)
	p.Ask(t.Context(), busy.Load, look)
	close(release)
	deadline := time.Now().Add(2 * time.Second)
	for runs.Load() < 2 && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	time.Sleep(20 * time.Millisecond)
	if n := runs.Load(); n != 2 {
		t.Errorf("%d looks, want 2", n)
	}
}

// A look waits twenty times what the last one took, where that is more
// than the minute.
func TestALookWaitsTwentyTimesTheLast(t *testing.T) {
	every, poll := pagesLookEvery, pagesLookPoll
	pagesLookEvery, pagesLookPoll = 0, time.Millisecond
	t.Cleanup(func() { pagesLookEvery, pagesLookPoll = every, poll })
	var p PagesLook
	var at [2]atomic.Int64
	var runs atomic.Int32
	look := func(context.Context) {
		// One look at a time: the count is this one's until it adds.
		at[runs.Load()].Store(time.Now().UnixNano())
		time.Sleep(10 * time.Millisecond)
		runs.Add(1)
	}
	idle := func() bool { return false }
	p.Ask(t.Context(), idle, look)
	for runs.Load() == 0 {
		time.Sleep(time.Millisecond)
	}
	p.Ask(t.Context(), idle, look)
	for end := time.Now().Add(2 * time.Second); runs.Load() < 2 && time.Now().Before(end); {
		time.Sleep(time.Millisecond)
	}
	if runs.Load() != 2 {
		t.Fatal("the second look did not run")
	}
	// The first ended about 10 ms after it began; the second began 200 ms
	// after that at least.
	if gap := time.Duration(at[1].Load() - at[0].Load()); gap < 200*time.Millisecond {
		t.Errorf("the second look began %s after the first", gap)
	}
}
