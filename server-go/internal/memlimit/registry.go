package memlimit

import (
	"path/filepath"
	"sync"
	"time"
)

// Class is what a program the server started is to the Studio, which
// decides which the Governor stops first.
type Class int

const (
	// Index is an indexing program (extract, embed): the index runs it
	// again with fewer workers, so it is stopped first.
	Index Class = iota
	// Work is anything that ends with its task or its person: a page
	// being drawn, a transfer, a tool call, a terminal, pw code's agents.
	// It fails and is asked for again.
	Work
	// Service is a long-lived helper the Studio relies on (the query
	// embedder, voice, Node, an endpoint): stopped only when nothing
	// else is left to stop.
	Service
)

func (c Class) String() string {
	switch c {
	case Index:
		return "indexing"
	case Service:
		return "service"
	}
	return "work"
}

// Stop is a program the Governor stopped.
type Stop struct {
	PID   int
	Name  string
	Class Class
	RSS   uint64 // the program's, with everything below it
	Total uint64 // the Studio's, the program included
	Limit uint64
	// Low is set when the computer, not the Studio, was out of memory.
	Low bool
	At  time.Time
}

var reg = struct {
	sync.Mutex
	class map[int]Class
	stops map[int]Stop
}{class: map[int]Class{}, stops: map[int]Stop{}}

// Mark says what the program the server just started as process pid is.
// A program not marked is Work, or Index when it is an indexing
// subcommand of this binary. The mark goes when the process does.
func Mark(pid int, c Class) {
	if pid <= 0 {
		return
	}
	reg.Lock()
	reg.class[pid] = c
	reg.Unlock()
}

// Handle follows one program for its owner: whether the Governor stopped
// it.
type Handle struct {
	since time.Time
	pid   int
}

// Track starts following a program of class c that is about to start;
// Started gives its process.
func Track(c Class) *Handle { return &Handle{since: time.Now(), pid: -int(c) - 1} }

// Started records the process the program runs as.
func (h *Handle) Started(pid int) {
	c := Class(-h.pid - 1)
	h.pid = pid
	Mark(pid, c)
}

// Stopped reports whether the Governor stopped the program, and how.
func (h *Handle) Stopped() (Stop, bool) {
	if h == nil || h.pid <= 0 {
		return Stop{}, false
	}
	reg.Lock()
	defer reg.Unlock()
	s, ok := reg.stops[h.pid]
	// A stop of an earlier process that had the same id is not this one's.
	return s, ok && !s.At.Before(h.since)
}

func noteStop(s Stop) {
	reg.Lock()
	defer reg.Unlock()
	for pid, old := range reg.stops {
		if time.Since(old.At) > time.Hour {
			delete(reg.stops, pid)
		}
	}
	reg.stops[s.PID] = s
}

// classOf is what the server's child p is.
func classOf(p Proc) Class {
	reg.Lock()
	c, ok := reg.class[p.PID]
	reg.Unlock()
	if ok {
		return c
	}
	args := cmdline(p.PID)
	if len(args) >= 2 && filepath.Base(args[0]) == "studio-server" {
		switch args[1] {
		case "extract", "embed":
			return Index
		case "embed-query":
			return Service
		}
	}
	return Work
}

// forget drops the marks of processes that are gone.
func forget(alive map[int]bool) {
	reg.Lock()
	defer reg.Unlock()
	for pid := range reg.class {
		if !alive[pid] {
			delete(reg.class, pid)
		}
	}
}
