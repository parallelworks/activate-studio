//go:build !windows

package main

// The background server's socket and the window's side of it (bghost.go),
// with a stand-in for the Supervisor, on a Unix-domain socket as on
// Windows. The Supervisor's own KeepAlive is tested against the stand-in
// server of supervisor_test.go.

import (
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeRunner stands in for the Supervisor behind a background server.
type fakeRunner struct {
	mu        sync.Mutex
	retried   int
	restarted []string
	stopped   chan struct{}
	once      sync.Once
}

func (f *fakeRunner) Run()      {}
func (f *fakeRunner) Port() int { return 0 }
func (f *fakeRunner) Retry()    { f.mu.Lock(); f.retried++; f.mu.Unlock() }
func (f *fakeRunner) Restart(r string) {
	f.mu.Lock()
	f.restarted = append(f.restarted, r)
	f.mu.Unlock()
}
func (f *fakeRunner) Stop() { f.once.Do(func() { close(f.stopped) }) }

type fakeHost struct {
	h      *serverHost
	run    *fakeRunner
	ended  chan struct{}
	silent bool // ended without a word, as a killed process
}

// startFakeHost serves a background server on sock as runServerHost does:
// it ends when its runner is stopped.
func startFakeHost(t *testing.T, sock, exe string) *fakeHost {
	t.Helper()
	_ = os.Remove(sock)
	l, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	f := &fakeHost{h: newServerHost(l, exe), run: &fakeRunner{stopped: make(chan struct{})}, ended: make(chan struct{})}
	f.h.sup = f.run
	go f.h.serve()
	go func() {
		<-f.run.stopped
		f.h.close(f.h.stoppedMsg())
		close(f.ended)
	}()
	t.Cleanup(f.run.Stop)
	return f
}

// kill ends the background server as Task Manager would: no last word.
func (f *fakeHost) kill() {
	f.h.close(hostMsg{})
}

type window struct {
	t      *testing.T
	h      *hostServer
	events chan ServerEvent
	starts chan struct{}
}

// newWindow follows the background server for dataDir; start stands in for
// starting the program with --background.
func newWindow(t *testing.T, dataDir, exe string, start func()) *window {
	w := &window{t: t, events: make(chan ServerEvent, 64), starts: make(chan struct{}, 8)}
	w.h = newHostServer(dataDir, exe, func() error { w.starts <- struct{}{}; start(); return nil },
		func(int, time.Duration) bool { return true }, func(e ServerEvent) { w.events <- e })
	w.h.attachFor = 5 * time.Second
	go w.h.Run()
	t.Cleanup(w.h.Stop)
	return w
}

func (w *window) next(kind string) ServerEvent {
	w.t.Helper()
	deadline := time.After(10 * time.Second)
	for {
		select {
		case e := <-w.events:
			if e.Kind == kind {
				return e
			}
		case <-deadline:
			w.t.Fatalf("no %q event", kind)
		}
	}
}

// shortRuntimeDir keeps the socket's path within a socket's limit.
func shortRuntimeDir(t *testing.T) string {
	dir, err := os.MkdirTemp("", "bgh")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	t.Setenv("XDG_RUNTIME_DIR", dir)
	return dir
}

func TestTheWindowStartsTheBackgroundServerAndLeavesItRunning(t *testing.T) {
	shortRuntimeDir(t)
	data := t.TempDir()
	sock := hostSocketPath(data)
	var host *fakeHost
	var mu sync.Mutex
	w := newWindow(t, data, "/app/ACTIVATE Studio.exe", func() {
		mu.Lock()
		defer mu.Unlock()
		host = startFakeHost(t, sock, "/app/ACTIVATE Studio.exe")
		// Busy with a restart when the window attaches.
		host.h.event(ServerEvent{Kind: "starting", Port: 4180, Reason: "exit-75"})
	})
	// The start page is showing, whatever the server was doing.
	if e := w.next("starting"); e.Reason != "launch" {
		t.Fatalf("first event %+v", e)
	}
	mu.Lock()
	h := host
	mu.Unlock()
	h.h.event(ServerEvent{Kind: "ready", Port: 4180, Reason: "exit-75"})
	if e := w.next("ready"); e.Reason != "launch" || e.Port != 4180 || w.h.Port() != 4180 {
		t.Fatalf("ready %+v, port %d", e, w.h.Port())
	}
	// Afterwards the Supervisor's reasons pass as they are.
	h.h.event(ServerEvent{Kind: "starting", Port: 4180, Reason: "exit-75"})
	h.h.event(ServerEvent{Kind: "ready", Port: 4180, Reason: "exit-75"})
	if e := w.next("ready"); e.Reason != "exit-75" {
		t.Fatalf("after a restart %+v", e)
	}
	w.h.Retry()
	w.h.Restart("relaunch")
	h.run.mu.Lock()
	retried, restarted := h.run.retried, h.run.restarted
	h.run.mu.Unlock()
	if retried != 1 || len(restarted) != 1 || restarted[0] != "relaunch" {
		t.Fatalf("retried %d, restarted %v", retried, restarted)
	}
	// The window closes: the background server runs on.
	w.h.Stop()
	time.Sleep(100 * time.Millisecond)
	select {
	case <-h.run.stopped:
		t.Fatal("closing the window stopped the background server")
	default:
	}
	// The window opened again attaches to it, starting nothing, and is told
	// where it is.
	again := newWindow(t, data, "/app/ACTIVATE Studio.exe", func() { t.Error("a second background server was started") })
	if e := again.next("ready"); e.Reason != "launch" || e.Port != 4180 {
		t.Fatalf("attached %+v", e)
	}
	if len(again.starts) != 0 {
		t.Fatal("started one")
	}
	// Stop Background Server: it ends, and the window says so.
	if !stopHost(sock, "", nil) {
		t.Fatal("stopHost found none")
	}
	<-h.ended
	if f := again.next("failed"); !strings.Contains(f.Message, "stopped") {
		t.Fatalf("failed %+v", f)
	}
	if stopHost(sock, "", nil) {
		t.Fatal("a stopped background server answered")
	}
}

// Setup stops it to replace the app (--stop install): the window closes
// rather than say it was stopped, and starts nothing.
func TestSetupClosesTheWindow(t *testing.T) {
	shortRuntimeDir(t)
	data := t.TempDir()
	sock := hostSocketPath(data)
	h := startFakeHost(t, sock, "/app/ACTIVATE Studio.exe")
	h.h.event(ServerEvent{Kind: "ready", Port: 4182, Reason: "launch"})
	w := newWindow(t, data, "/app/ACTIVATE Studio.exe", func() { t.Error("a background server was started") })
	w.next("ready")
	if !stopHost(sock, "install", nil) {
		t.Fatal("stopHost found none")
	}
	<-h.ended
	e := w.next("closing")
	if !strings.Contains(e.Message, "Installing") {
		t.Fatalf("closing %+v", e)
	}
	time.Sleep(200 * time.Millisecond)
	for len(w.events) > 0 {
		if e := <-w.events; e.Kind == "failed" {
			t.Fatalf("the window said %+v", e)
		}
	}
	if len(w.starts) != 0 {
		t.Fatal("it started the background server again")
	}
}

// Ended without a word (Task Manager, a crash): the window starts it again
// and the page reloads once it answers.
func TestABackgroundServerThatDiesIsStartedAgain(t *testing.T) {
	shortRuntimeDir(t)
	data := t.TempDir()
	sock := hostSocketPath(data)
	hosts := make(chan *fakeHost, 4)
	w := newWindow(t, data, "/app/s.exe", func() {
		f := startFakeHost(t, sock, "/app/s.exe")
		f.h.event(ServerEvent{Kind: "ready", Port: 4181, Reason: "launch"})
		hosts <- f
	})
	w.next("ready")
	first := <-hosts
	first.kill()
	if e := w.next("starting"); e.Reason != "away" {
		t.Fatalf("away %+v", e)
	}
	if e := w.next("ready"); e.Reason != "back" {
		t.Fatalf("back %+v", e)
	}
	if n := len(w.starts); n != 2 {
		t.Fatalf("started %d times", n)
	}
	<-hosts
}

// A background server of another copy of the app (an install moved
// elsewhere) is stopped, and this copy's started in its place.
func TestAnotherCopysBackgroundServerIsReplaced(t *testing.T) {
	shortRuntimeDir(t)
	data := t.TempDir()
	sock := hostSocketPath(data)
	other := startFakeHost(t, sock, "/old/ACTIVATE Studio.exe")
	other.h.event(ServerEvent{Kind: "ready", Port: 4182})
	mine := make(chan *fakeHost, 1)
	w := newWindow(t, data, "/new/ACTIVATE Studio.exe", func() {
		f := startFakeHost(t, sock, "/new/ACTIVATE Studio.exe")
		f.h.event(ServerEvent{Kind: "ready", Port: 4183})
		mine <- f
	})
	if e := w.next("ready"); e.Port != 4183 {
		t.Fatalf("ready %+v", e)
	}
	select {
	case <-other.ended:
	case <-time.After(5 * time.Second):
		t.Fatal("the other copy's background server was left running")
	}
	<-mine
}

func TestSameProgram(t *testing.T) {
	if !sameProgram("/a/b/../c.exe", "/a/c.exe") || sameProgram("/a/c.exe", "/b/c.exe") {
		t.Fatal("sameProgram")
	}
}

// Under KeepAlive a server that stops is started again after the pause, as
// studio-run.sh's loop does, without Try Again; the log says when.
func TestKeepAliveStartsAStoppedServerAgain(t *testing.T) {
	was := keepAliveFirst
	keepAliveFirst = 200 * time.Millisecond
	t.Cleanup(func() { keepAliveFirst = was })
	h := newHarnessWith(t, func(s *Supervisor) { s.KeepAlive = true })
	h.next("ready")
	h.trigger(3)
	h.next("failed")
	if e := h.next("ready"); e.Reason != "keep-alive" {
		t.Fatalf("reason %q", e.Reason)
	}
	b, _ := os.ReadFile(filepath.Join(h.data, "logs", "studio.log"))
	if !strings.Contains(string(b), "starting it again in 200ms") {
		t.Fatalf("log:\n%s", b)
	}
}

// At the session's end the window does not stop the background server's
// server: that server is first in Windows' order and stops it itself. The
// window waits for its connection to end, shows the page nothing of it, and
// does not start a background server again.
func TestAtTheSessionsEndTheWindowWaitsForTheBackgroundServer(t *testing.T) {
	for _, how := range []string{"stopped", "killed"} {
		t.Run(how, func(t *testing.T) {
			shortRuntimeDir(t)
			data := t.TempDir()
			sock := hostSocketPath(data)
			hosts := make(chan *fakeHost, 4)
			w := newWindow(t, data, "/app/s.exe", func() {
				f := startFakeHost(t, sock, "/app/s.exe")
				f.h.event(ServerEvent{Kind: "ready", Port: 4181, Reason: "launch"})
				hosts <- f
			})
			w.next("ready")
			f := <-hosts
			done := make(chan struct{})
			go func() { w.h.endSession(); close(done) }()
			select {
			case <-done:
				t.Fatal("the window did not wait for the background server")
			case <-time.After(300 * time.Millisecond):
			}
			select {
			case <-f.run.stopped:
				t.Fatal("the window stopped the background server's server")
			default:
			}
			if how == "stopped" {
				f.run.Stop()
			} else {
				f.kill()
			}
			select {
			case <-done:
			case <-time.After(5 * time.Second):
				t.Fatal("the window still waits after the background server ended")
			}
			time.Sleep(500 * time.Millisecond)
			if n := len(w.starts); n != 1 {
				t.Fatalf("the background server was started %d times", n)
			}
			select {
			case e := <-w.events:
				t.Fatalf("the page was shown %+v", e)
			default:
			}
		})
	}
}

// A window with no background server to follow does not wait.
func TestAtTheSessionsEndAWindowWithNothingToFollowGoesAtOnce(t *testing.T) {
	h := newHostServer(t.TempDir(), "/app/s.exe", func() error { return nil }, nil, func(ServerEvent) {})
	start := time.Now()
	h.endSession()
	if d := time.Since(start); d > time.Second {
		t.Fatalf("waited %v", d)
	}
}

// A sign-out the person cancels on Windows' own screen after the background
// server stopped its server. A window not asked yet shows that the
// background server was stopped, with Try Again, which starts it again. A
// window that was asked, and still runs a while after, follows a background
// server again on its own.
func TestASignOutCancelledAfterTheBackgroundServerStopped(t *testing.T) {
	t.Run("window not asked", func(t *testing.T) {
		shortRuntimeDir(t)
		data := t.TempDir()
		sock := hostSocketPath(data)
		w := newWindow(t, data, "/app/s.exe", func() {
			f := startFakeHost(t, sock, "/app/s.exe")
			f.h.event(ServerEvent{Kind: "ready", Port: 4181, Reason: "launch"})
			go func() { time.Sleep(200 * time.Millisecond); f.run.Stop() }()
		})
		w.next("ready")
		if e := w.next("failed"); !strings.Contains(e.Message, "background server was stopped") {
			t.Fatalf("failed %+v", e)
		}
		if n := len(w.starts); n != 1 {
			t.Fatalf("started %d times before Try Again", n)
		}
		w.h.Retry()
		w.next("ready")
		if n := len(w.starts); n != 2 {
			t.Fatalf("Try Again started it %d times", n-1)
		}
	})
	t.Run("window asked", func(t *testing.T) {
		old := sessionResume
		sessionResume = 300 * time.Millisecond
		t.Cleanup(func() { sessionResume = old })
		shortRuntimeDir(t)
		data := t.TempDir()
		sock := hostSocketPath(data)
		hosts := make(chan *fakeHost, 4)
		w := newWindow(t, data, "/app/s.exe", func() {
			f := startFakeHost(t, sock, "/app/s.exe")
			f.h.event(ServerEvent{Kind: "ready", Port: 4181, Reason: "launch"})
			hosts <- f
		})
		w.next("ready")
		f := <-hosts
		done := make(chan struct{})
		go func() { w.h.endSession(); close(done) }()
		time.Sleep(100 * time.Millisecond)
		f.run.Stop()
		<-done
		if e := w.next("ready"); e.Reason != "launch" {
			t.Fatalf("ready %+v", e)
		}
		if n := len(w.starts); n != 2 {
			t.Fatalf("started %d times", n)
		}
		if w.h.isEnding() {
			t.Fatal("still ending")
		}
	})
}
