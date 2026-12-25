package pwcode

import (
	"sync"

	"github.com/parallelworks/activate-studio/server-go/internal/jsonv"
)

// The Studio is the subreaper of what it starts (memlimit.Govern), and a
// daemon pw starts leaves the start command for the Studio. One that is
// killed is then a zombie child of the Studio until the Studio waits for
// it, and pw counts its pid alive: a session it held stays "open in
// another piko". memlimit waits for a child it never saw below another
// parent only after ten minutes, since an exec.Cmd of the server may still
// wait for it. A daemon of this host whose status the Studio read is no
// exec.Cmd's: once its socket is dead and it has ended as a child of the
// Studio, it is waited for at once, by its pid and start (with a second's
// patience while its threads end, waitIfOurZombie), and where that missed
// it, at the next status any daemon answers.

// reapFields is the part of a Service this file keeps.
type reapFields struct {
	seenMu sync.Mutex
	// seen is each daemon of this host that answered: pid, its start.
	seen map[int]int64
	// reapOf stands in for waitIfOurZombie, in tests.
	reapOf func(pid int, start int64) bool
}

// noteDaemon keeps the daemon of this host whose status is st, and tries
// the others kept (reapDaemons).
func (s *Service) noteDaemon(st *jsonv.Object) {
	pid := pidOf(st)
	if pid <= 1 {
		return
	}
	s.seenMu.Lock()
	_, ok := s.seen[pid]
	others := len(s.seen) > 1 || len(s.seen) == 1 && !ok
	s.seenMu.Unlock()
	if others {
		s.reapDaemons(pid)
	}
	if ok {
		return
	}
	start, ok := daemonStart(pid)
	if !ok {
		return
	}
	s.seenMu.Lock()
	defer s.seenMu.Unlock()
	if s.seen == nil {
		s.seen = map[int]int64{}
	}
	s.seen[pid] = start
}

// reapDaemons waits for each daemon kept, but the one with pid answering,
// that has ended as a child of the Studio, and forgets those gone. It runs
// where a status fails, and where one succeeds with a daemon other than
// one kept, so one missed before is taken then.
func (s *Service) reapDaemons(answering int) {
	s.seenMu.Lock()
	seen := make(map[int]int64, len(s.seen))
	for pid, start := range s.seen {
		if pid != answering {
			seen[pid] = start
		}
	}
	s.seenMu.Unlock()
	reap := waitIfOurZombie
	if s.reapOf != nil {
		reap = s.reapOf
	}
	for pid, start := range seen {
		if !reap(pid, start) {
			continue
		}
		s.seenMu.Lock()
		if s.seen[pid] == start {
			delete(s.seen, pid)
		}
		s.seenMu.Unlock()
	}
}

// daemonAlive is processAlive for a daemon of this host, waited for first
// where it ended as a zombie child of the Studio.
func (s *Service) daemonAlive(pid int) bool {
	s.reapDaemons(0)
	return processAlive(pid)
}
