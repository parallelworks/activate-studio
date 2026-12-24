package pwcode

import (
	"context"
	"errors"
	"net/http"
	"os"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/jsonv"
)

// pw renames its daemon process ("pw code[v8.5.0] daemon run"), and the
// longer name is written over what /proc/<pid>/environ shows: the endpoint
// daemon's environment cannot be read on Linux. Where it cannot, the
// daemon is used only where this Studio is proved to have started it, from
// endpointEnv(): no daemon answered before the start, the one that answers
// is the socket's peer, of this account, and started after the start was
// called. Its pid is kept with its start, so a pid used again by another
// process is never taken for it. Where the environment can be read, the
// check of endpointProcess decides, as before.

// whyUnread is the endpoint daemon refused for an environment that could
// not be read.
const whyUnread = "its environment could not be read"

// startedDaemon is a process by its pid and its start.
type startedDaemon struct {
	pid   int
	start int64
}

// pidOf is the pid a daemon's status gives.
func pidOf(st *jsonv.Object) int {
	n, _ := jsonv.Num(jsonv.Path(st, "pid"))
	return int(n)
}

// endpointPeer is the pid and uid of the process that answers on the
// endpoint daemon's socket.
func (s *Service) endpointPeer(ctx context.Context) (int, int, error) {
	if s.peerOf != nil {
		return s.peerOf(ctx)
	}
	c, err := s.dialEndpoint(ctx)
	if err != nil {
		return 0, 0, err
	}
	defer c.Close()
	return socketPeer(c)
}

func (s *Service) startOfPid(pid int) (int64, error) {
	if s.startOf != nil {
		return s.startOf(pid)
	}
	return processStart(pid)
}

func (s *Service) startNow() (int64, error) {
	if s.clockOf != nil {
		return s.clockOf()
	}
	return startClock()
}

// proveStarted keeps the daemon whose status is st as the one this Studio
// started where that is proved: it is the socket's peer, of this account,
// and started after called (startNow before the start command). The caller
// saw no daemon answer before it started one.
func (s *Service) proveStarted(ctx context.Context, st *jsonv.Object, called int64) {
	pid := pidOf(st)
	if pid <= 1 {
		return
	}
	peer, uid, err := s.endpointPeer(ctx)
	if err != nil || peer != pid || uid != os.Getuid() {
		return
	}
	start, err := s.startOfPid(pid)
	if err != nil || start <= called {
		return
	}
	s.endpointMu.Lock()
	s.endpointOurs = startedDaemon{pid: pid, start: start}
	s.endpointMu.Unlock()
	s.platforms.at(daemonAt{endpoint: true}.id()).forget()
}

// startedHere says whether pid is the daemon this Studio was proved to
// start: the same process (its start unchanged), and still the socket's
// peer.
func (s *Service) startedHere(ctx context.Context, pid int) bool {
	s.endpointMu.Lock()
	ours := s.endpointOurs
	s.endpointMu.Unlock()
	if pid <= 1 || ours.pid != pid {
		return false
	}
	if start, err := s.startOfPid(pid); err != nil || start != ours.start {
		return false
	}
	peer, uid, err := s.endpointPeer(ctx)
	return err == nil && peer == pid && uid == os.Getuid()
}

// endpointStarted is endpointProcess for the daemon this Studio started:
// its environment is endpointEnv(), though it cannot be read; its account
// and command line are still looked at.
func endpointStarted(f process) string {
	pwContext, host, _ := daemonFlags(f.args)
	switch {
	case f.uid == "" || f.uid != f.me:
		return "it runs as another account"
	case pwContext != "" || host != "":
		return "it was started for a platform"
	}
	return ""
}

// startAndProve starts the endpoint daemon, where none answers, and waits
// for it to answer; the one that answers is kept as this Studio's where
// that is proved.
func (s *Service) startAndProve(ctx context.Context) (*jsonv.Object, error) {
	called, clockErr := s.startNow()
	if _, err := s.p.Exec(ctx, []string{"code", "daemon", "start"}, endpointStartOptions(s)); err != nil {
		return nil, &DaemonError{Message: "could not start piko for your endpoint: " + sliceRunes(trimJS(errText(err)), 300), Unreached: true}
	}
	var st *jsonv.Object
	for i := 0; i < 40 && st == nil; i++ {
		time.Sleep(250 * time.Millisecond)
		st = s.Status(ctx, s.endpoint)
	}
	if st == nil {
		return nil, &DaemonError{Message: "piko for your endpoint did not answer", Unreached: true}
	}
	if clockErr == nil {
		s.proveStarted(ctx, st, called)
	}
	return st, nil
}

// startUnreadAgain stops the endpoint daemon whose status is st, found
// running with an environment that cannot be read, and starts it again,
// its sessions kept. A stop that fails, or a daemon that still answers,
// is refused as before (refused).
func (s *Service) startUnreadAgain(ctx context.Context, st *jsonv.Object, refused error) (*jsonv.Object, error) {
	old := pidOf(st)
	// A process that is gone does not answer: one that says it is is not
	// sent anything.
	if old <= 1 || !processAlive(old) {
		return nil, refused
	}
	if _, err := s.endpoint.Call(ctx, http.MethodPost, "/v1/shutdown", nil, stopLimit); err != nil && !notRunning(err) {
		var de *DaemonError
		if !errors.As(err, &de) || !de.Unreached {
			return nil, refused
		}
	}
	for until := time.Now().Add(stopLimit); ; {
		alive := processAlive(old)
		answers := s.Status(ctx, s.endpoint) != nil
		if !answers && !alive {
			break
		}
		// A process that is gone does not answer: one that does is not it.
		if answers && !alive {
			return nil, refused
		}
		if time.Now().After(until) || ctx.Err() != nil {
			return nil, refused
		}
		time.Sleep(100 * time.Millisecond)
	}
	s.platforms.at(daemonAt{endpoint: true}.id()).forget()
	return s.startAndProve(ctx)
}
