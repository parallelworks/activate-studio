package memlimit

import (
	"context"
	"sync"
	"sync/atomic"
	"time"
)

// firstNeed is the room the first piece of work waits for, and firstWait
// how long at most.
const firstNeed = 64 << 20

var firstWait = 2 * time.Minute

// Budget is a process's share of the limit, handed out to its workers.
type Budget struct {
	Limit uint64
	// RSS is the memory the process holds; SelfRSS when nil.
	RSS func() uint64
	// Whole is the Studio's limit, and Studio what the whole Studio
	// holds, its server and every program it started, as Watch keeps it:
	// a worker waits as well while the rest of the Studio leaves no room.
	// Zero or nil: not looked at.
	Whole  uint64
	Studio *atomic.Uint64

	mu       sync.Mutex
	inFlight int
	reserved uint64
}

// Room waits until this process has room under its limit for one more
// piece of work that may hold need bytes: nothing else in flight, or what
// is reserved, what the process holds and what the Studio holds all leave
// that much. It returns a release for the reservation, and false when ctx
// ends first.
func (b *Budget) Room(ctx context.Context, need uint64) (release func(), ok bool) {
	if b == nil || b.Limit == 0 {
		return func() {}, true
	}
	need = min(need, b.Limit)
	start := time.Now()
	for {
		// Measured outside the lock: reading the process table is slow
		// next to handing out work.
		rss := b.rss()
		whole := b.Whole == 0 || b.Studio == nil || b.Studio.Load()+need <= b.Whole
		// The first piece goes ahead whatever it may need, or nothing
		// would: once the rest of the Studio leaves it some room, or after
		// a while (it is stopped if it does not fit, and left out).
		alone := b.Whole == 0 || b.Studio == nil || b.Studio.Load()-min(rss, b.Studio.Load())+firstNeed <= b.Whole || time.Since(start) > firstWait
		b.mu.Lock()
		if b.inFlight == 0 && alone || (b.reserved+need <= b.Limit && rss+need <= b.Limit && whole) {
			b.inFlight++
			b.reserved += need
			b.mu.Unlock()
			var once sync.Once
			return func() {
				once.Do(func() {
					b.mu.Lock()
					b.inFlight--
					b.reserved -= need
					b.mu.Unlock()
				})
			}, true
		}
		b.mu.Unlock()
		select {
		case <-ctx.Done():
			return func() {}, false
		case <-time.After(200 * time.Millisecond):
		}
	}
}

func (b *Budget) rss() uint64 {
	if b.RSS != nil {
		return b.RSS()
	}
	return SelfRSS()
}

// Watch keeps what the Studio under server holds in the returned value,
// read twice a second, until ctx ends, and calls gone once server is no
// longer this process's parent: the server died and this program was left
// behind, outside any Studio's limit.
func Watch(ctx context.Context, server int, parent func() int, gone func()) *atomic.Uint64 {
	v := &atomic.Uint64{}
	t, _ := Tree(server)
	v.Store(t)
	go func() {
		tick := time.NewTicker(500 * time.Millisecond)
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
			}
			if parent() != server {
				gone()
				return
			}
			t, _ := Tree(server)
			v.Store(t)
		}
	}()
	return v
}
