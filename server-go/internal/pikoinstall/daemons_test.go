package pikoinstall

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"
)

// quick shortens the waits: for the turns, and for pw's own move.
func quick(t *testing.T) {
	ow, oh := waitEvery, handOverWait
	waitEvery, handOverWait = 10*time.Millisecond, 30*time.Millisecond
	t.Cleanup(func() { waitEvery, handOverWait = ow, oh })
}

// fakeDaemon is a piko daemon for the tests: it answers while up, runs
// turns, stops and starts, and keeps the order of what it was asked.
type fakeDaemon struct {
	mu      sync.Mutex
	name    string
	up      bool
	version string
	pid     int
	turns   int
	// onTurns, where set, gives the turns at each look (counted from 1).
	onTurns func(look int) int
	looks   int
	stops   int
	starts  int
	stopErr error
	// startAs is the version it starts again with ("" keeps its own).
	startAs func() string
	log     *[]string
}

func (f *fakeDaemon) note(s string) {
	if f.log != nil {
		*f.log = append(*f.log, s)
	}
}

func (f *fakeDaemon) daemon() Daemon {
	name := f.name
	if name == "" {
		name = "piko"
	}
	return Daemon{
		Name: name,
		State: func(context.Context) *DaemonState {
			f.mu.Lock()
			defer f.mu.Unlock()
			if !f.up {
				return nil
			}
			return &DaemonState{Version: f.version, PID: f.pid}
		},
		Turns: func(context.Context) (int, error) {
			f.mu.Lock()
			defer f.mu.Unlock()
			if !f.up {
				return 0, nil
			}
			f.looks++
			if f.onTurns != nil {
				f.turns = f.onTurns(f.looks)
			}
			return f.turns, nil
		},
		Stop: func(context.Context) error {
			f.mu.Lock()
			defer f.mu.Unlock()
			f.note("stop " + name)
			if f.stopErr != nil {
				return f.stopErr
			}
			f.stops++
			f.up = false
			return nil
		},
		Start: func(context.Context) error {
			f.mu.Lock()
			defer f.mu.Unlock()
			f.note("start " + name)
			if f.startAs == nil {
				return errors.New("no pw to start")
			}
			f.starts++
			f.up, f.version, f.pid = true, f.startAs(), f.pid+1
			return nil
		},
	}
}

func (f *fakeDaemon) set(fn func(f *fakeDaemon)) {
	f.mu.Lock()
	defer f.mu.Unlock()
	fn(f)
}

func (f *fakeDaemon) get(fn func(f *fakeDaemon) int) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return fn(f)
}

func daemonsOf(fs ...*fakeDaemon) func() []Daemon {
	return func() []Daemon {
		out := make([]Daemon, 0, len(fs))
		for _, f := range fs {
			out = append(out, f.daemon())
		}
		return out
	}
}
