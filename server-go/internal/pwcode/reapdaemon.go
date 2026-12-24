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
// exec.Cmd's: once its socket is dead and it is a zombie child of the
// Studio, it is waited for at once, by its pid and start.

// reapFields is the part of a Service this file keeps.
type reapFields struct {
	seenMu sync.Mutex
	// seen is each daemon of this host that answered: pid, its start.
	seen map[int]int64
}

// noteDaemon keeps the daemon of this host whose status is st.
func (s *Service) noteDaemon(st *jsonv.Object) {
	pid := pidOf(st)
	if pid <= 1 {
		return
	}
	s.seenMu.Lock()
	_, ok := s.seen[pid]
	s.seenMu.Unlock()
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

// reapDaemons waits for each daemon kept that is now a zombie child of the
// Studio, and forgets those gone.
func (s *Service) reapDaemons() {
	s.seenMu.Lock()
	seen := make(map[int]int64, len(s.seen))
	for pid, start := range s.seen {
		seen[pid] = start
	}
	s.seenMu.Unlock()
	for pid, start := range seen {
		if !waitIfOurZombie(pid, start) {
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
	s.reapDaemons()
	return processAlive(pid)
}
