package pwcode

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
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
//
// The proof outlives the Studio: pw's daemon goes on, its turns too, after
// the Studio stops, and a Studio started again (an update, say) takes it
// as its own only by what it kept (proofName, in the Studio's own folder,
// written by proveStarted alone): the same pid and start, of this boot of
// the system, and the socket's peer, of this account. Anything missing or
// different stops it and starts it again, as for one found running. The
// file is no defence against a program running as the same person, which
// could write it, or answer on the socket as the daemon; neither is the
// check without it. It keeps the Studio from taking a daemon it did not
// start for its own, not the person's own programs out.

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
	s.keepProof(startedDaemon{pid: pid, start: start})
	s.platforms.at(daemonAt{endpoint: true}.id()).forget()
}

// proofName is the file in the Studio's own folder (endpointBase) that
// keeps the endpoint daemon proved its own, for a Studio started again.
const proofName = "endpoint-started.json"

// keptProof is what proofName holds: the daemon's pid and start, and the
// boot of the system they are of.
type keptProof struct {
	PID   int    `json:"pid"`
	Start int64  `json:"start"`
	Boot  string `json:"boot"`
}

func (s *Service) proofFile() string {
	b := s.endpointBase()
	if b == "" {
		return ""
	}
	return filepath.Join(b, proofName)
}

func (s *Service) bootNow() (string, error) {
	if s.bootOf != nil {
		return s.bootOf()
	}
	return bootID()
}

// keepProof writes d, proved this Studio's, to proofName (0600, whole or
// not at all). Where this boot cannot be named, nothing is kept, and a
// Studio started again stops the daemon and starts it again.
func (s *Service) keepProof(d startedDaemon) {
	f := s.proofFile()
	boot, err := s.bootNow()
	if f == "" || err != nil || boot == "" {
		return
	}
	b, err := json.Marshal(keptProof{PID: d.pid, Start: d.start, Boot: boot})
	if err != nil || os.MkdirAll(filepath.Dir(f), 0o700) != nil {
		return
	}
	tmp, err := os.CreateTemp(filepath.Dir(f), proofName+".*")
	if err != nil {
		return
	}
	_, werr := tmp.Write(b)
	cerr := tmp.Close()
	if werr != nil || cerr != nil || os.Chmod(tmp.Name(), 0o600) != nil || os.Rename(tmp.Name(), f) != nil {
		os.Remove(tmp.Name())
	}
}

// keptDaemon is the daemon an earlier run of this Studio proved its own,
// where proofName names one of this boot of the system.
func (s *Service) keptDaemon() (startedDaemon, bool) {
	f := s.proofFile()
	if f == "" {
		return startedDaemon{}, false
	}
	b, err := os.ReadFile(f)
	if err != nil {
		return startedDaemon{}, false
	}
	var k keptProof
	if json.Unmarshal(b, &k) != nil || k.PID <= 1 || k.Start <= 0 || k.Boot == "" {
		return startedDaemon{}, false
	}
	if boot, err := s.bootNow(); err != nil || boot != k.Boot {
		return startedDaemon{}, false
	}
	return startedDaemon{pid: k.PID, start: k.Start}, true
}

// startedHere says whether pid is the daemon this Studio was proved to
// start: the same process (its start unchanged), and still the socket's
// peer.
//
// One proved by an earlier run of this Studio counts where proofName keeps
// it (keptDaemon), on the same checks.
func (s *Service) startedHere(ctx context.Context, pid int) bool {
	s.endpointMu.Lock()
	ours := s.endpointOurs
	s.endpointMu.Unlock()
	if pid <= 1 {
		return false
	}
	kept := false
	if ours.pid != pid {
		k, ok := s.keptDaemon()
		if !ok || k.pid != pid {
			return false
		}
		ours, kept = k, true
	}
	if start, err := s.startOfPid(pid); err != nil || start != ours.start {
		return false
	}
	peer, uid, err := s.endpointPeer(ctx)
	if err != nil || peer != pid || uid != os.Getuid() {
		return false
	}
	if kept {
		s.endpointMu.Lock()
		s.endpointOurs = ours
		s.endpointMu.Unlock()
	}
	return true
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
	if err := s.startCommand(ctx, []string{"code", "daemon", "start"}, endpointStartOptions(s)); err != nil {
		if IsGone(err) {
			return nil, err
		}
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
	if old <= 1 || !s.daemonAlive(old) {
		return nil, refused
	}
	if _, err := s.endpoint.Call(ctx, http.MethodPost, "/v1/shutdown", nil, stopLimit); err != nil && !notRunning(err) {
		var de *DaemonError
		if !errors.As(err, &de) || !de.Unreached {
			return nil, refused
		}
	}
	for until := time.Now().Add(stopLimit); ; {
		alive := s.daemonAlive(old)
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
