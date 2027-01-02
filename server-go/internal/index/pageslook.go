package index

import (
	"context"
	"os"
	"sync"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/extract"
	"github.com/parallelworks/activate-studio/server-go/internal/extract/pagesread"
)

// PagesLookPace is the pause after each entry a look over a cache gives a
// record, so that it keeps to the background.
const PagesLookPace = 5 * time.Millisecond

// pagesLookEvery is how often a library's cache is looked over at most.
var pagesLookEvery = time.Minute

// PagesLook runs the looks over one library's extraction cache
// (extract.NotePages) one at a time, when the library's passes are not
// running, and after the last look at least a minute or twenty times what
// it took, whichever is longer: an ask while one runs, or before then,
// runs once after it. A look over 100,000 PDF entries and 300,000 others
// takes about a second.
type PagesLook struct {
	mu          sync.Mutex
	busy, again bool
	last        time.Time
	// took is how long the last look took: the next waits twenty times
	// that where it is more than the minute.
	took time.Duration
}

// pagesLookFactor is how many times its last look's time a library's next
// look waits at least.
const pagesLookFactor = 20

// pagesLookPoll is how often a look waiting for a library's passes to end
// asks again.
var pagesLookPoll = 2 * time.Second

// Ask runs look in the background, now or after the look before it, once
// busy (the library's passes run) is false.
func (p *PagesLook) Ask(ctx context.Context, busy func() bool, look func(context.Context)) {
	p.mu.Lock()
	if p.busy {
		p.again = true
		p.mu.Unlock()
		return
	}
	p.busy = true
	p.mu.Unlock()
	go func() {
		for {
			p.mu.Lock()
			wait := time.Until(p.last.Add(max(pagesLookEvery, pagesLookFactor*p.took)))
			p.mu.Unlock()
			if wait > 0 {
				select {
				case <-ctx.Done():
				case <-time.After(wait):
				}
			}
			for ctx.Err() == nil && busy() {
				select {
				case <-ctx.Done():
				case <-time.After(pagesLookPoll):
				}
			}
			began := time.Now()
			if ctx.Err() == nil {
				look(ctx)
			}
			p.mu.Lock()
			p.last = time.Now()
			p.took = p.last.Sub(began)
			if !p.again || ctx.Err() != nil {
				p.busy, p.again = false, false
				p.mu.Unlock()
				return
			}
			p.again = false
			p.mu.Unlock()
		}
	}()
}

// LookPages looks over a library's extraction cache and says what its card
// says of the documents read in part, nil for none. keep is true where the
// look did not end (stopped, or its passes ran): the count from before
// stands. A library with no cache counts nothing: nothing is claimed.
func LookPages(ctx context.Context, o extract.NoteOptions) (count *pagesread.Count, keep bool) {
	if _, err := os.Stat(o.CacheRoot); err != nil {
		return nil, false
	}
	got, err := extract.NotePages(ctx, o)
	if err != nil || !got.Complete {
		return nil, true
	}
	return got.Count(), false
}

// lookPages asks for a look over the main library's extraction cache, in
// the background, after the index work began (Start).
func (ix *Indexer) lookPages() {
	ix.mu.Lock()
	ctx := ix.pagesCtx
	ix.mu.Unlock()
	if ctx == nil || ix.library != "" {
		return
	}
	ix.pages.Ask(ctx, ix.Running, func(ctx context.Context) {
		c, keep := LookPages(ctx, extract.NoteOptions{KBRoot: ix.P.KBRoot, CacheRoot: ix.P.ExtractCache, Pace: PagesLookPace, Busy: ix.Running})
		if !keep {
			ix.pagesNotRead.Store(c)
		}
	})
}

// PagesNotRead is what the main library's card says of its long scanned
// documents read in part: nil for none, or before the first look ends.
func (ix *Indexer) PagesNotRead() *pagesread.Count { return ix.pagesNotRead.Load() }
