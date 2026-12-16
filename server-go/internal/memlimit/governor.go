package memlimit

import (
	"context"
	"sync"
	"time"
)

// Stop is a program the Governor stopped.
type Stop struct {
	PID   int
	Name  string
	RSS   uint64 // the program's
	Total uint64 // the Studio's, the program included
	Limit uint64
	At    time.Time
}

var (
	stopsMu sync.Mutex
	stops   = map[int]Stop{}
)

// Stopped reports whether the Governor stopped process pid, or the process
// group pid leads, for being over the limit.
func Stopped(pid int) (Stop, bool) {
	stopsMu.Lock()
	defer stopsMu.Unlock()
	s, ok := stops[pid]
	return s, ok
}

func noteStop(s Stop, pgid int) {
	stopsMu.Lock()
	defer stopsMu.Unlock()
	for pid, old := range stops {
		if time.Since(old.At) > time.Hour {
			delete(stops, pid)
		}
	}
	stops[s.PID] = s
	if pgid > 0 {
		stops[pgid] = s
	}
}

// Room waits until this process has room under limit for one more piece of
// work that may hold need bytes: nothing else in flight, or both what is
// reserved and what is resident leave that much. It returns a release for
// the reservation, and false when ctx ends first.
func (b *Budget) Room(ctx context.Context, need uint64) (release func(), ok bool) {
	if b == nil || b.Limit == 0 {
		return func() {}, true
	}
	need = min(need, b.Limit)
	for {
		b.mu.Lock()
		rss := b.rss()
		whole := b.Whole == 0 || b.WholeRSS == nil || b.WholeRSS()+need <= b.Whole
		if b.inFlight == 0 || (b.reserved+need <= b.Limit && rss+need <= b.Limit && whole) {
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

// Budget is a process's share of the limit, handed out to its workers.
type Budget struct {
	Limit uint64
	// RSS is the process's resident memory; SelfRSS when nil.
	RSS func() uint64
	// Whole is the Studio's limit and WholeRSS what the Studio holds, its
	// server and every program it started: a worker waits as well while
	// the rest of the Studio leaves no room. Zero or nil: not looked at.
	Whole    uint64
	WholeRSS func() uint64

	mu       sync.Mutex
	inFlight int
	reserved uint64
}

func (b *Budget) rss() uint64 {
	if b.RSS != nil {
		return b.RSS()
	}
	return SelfRSS()
}
