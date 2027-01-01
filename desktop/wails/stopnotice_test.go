package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeNotice records what was done to the small window.
type fakeNotice struct {
	mu     sync.Mutex
	did    []string
	texts  []string
	noOpen bool
}

func (f *fakeNotice) note(s string) { f.mu.Lock(); f.did = append(f.did, s); f.mu.Unlock() }
func (f *fakeNotice) open(title, text string) bool {
	if f.noOpen {
		return false
	}
	f.note("open")
	f.mu.Lock()
	f.texts = append(f.texts, text)
	f.mu.Unlock()
	return true
}
func (f *fakeNotice) show() { f.note("show") }
func (f *fakeNotice) set(text string) {
	f.note("set")
	f.mu.Lock()
	f.texts = append(f.texts, text)
	f.mu.Unlock()
}
func (f *fakeNotice) pump()  {}
func (f *fakeNotice) close() { f.note("close") }
func (f *fakeNotice) got() (did, texts []string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.did...), append([]string(nil), f.texts...)
}

func shortNotice(t *testing.T, d time.Duration) {
	t.Helper()
	was := noticeAfter
	noticeAfter = d
	t.Cleanup(func() { noticeAfter = was })
}

// The small window opens only once the wait has taken noticeAfter, says
// what the stage says, follows it, and goes when the wait ends.
func TestTheSmallWindowOpensAfterTheWaitAndFollowsTheStage(t *testing.T) {
	shortNotice(t, 100*time.Millisecond)
	f := &fakeNotice{}
	words := "first"
	n := newStopNotice(f, func() string { return words })
	if n.update(func() bool { return false }); len(f.did) != 0 {
		t.Fatalf("opened before the wait: %v", f.did)
	}
	time.Sleep(150 * time.Millisecond)
	n.update(func() bool { return false })
	n.update(func() bool { return false })
	words = "second"
	n.update(func() bool { return false })
	n.close()
	did, texts := f.got()
	if strings.Join(did, " ") != "open show set close" || strings.Join(texts, " ") != "first second" {
		t.Errorf("did %v, said %v", did, texts)
	}
}

// One whose wait ended as it was made is closed before it is shown, so it
// never draws.
func TestTheSmallWindowIsNotShownIfTheOldOneWentAsItOpened(t *testing.T) {
	shortNotice(t, 0)
	f := &fakeNotice{}
	n := newStopNotice(f, func() string { return "w" })
	if !n.update(func() bool { return true }) {
		t.Error("update did not say the wait ended")
	}
	n.close()
	if did, _ := f.got(); strings.Join(did, " ") != "open close" {
		t.Errorf("did %v", did)
	}
}

// Without a display (open fails) nothing more is asked of it.
func TestNoSmallWindowWithoutADisplay(t *testing.T) {
	shortNotice(t, 0)
	f := &fakeNotice{noOpen: true}
	n := newStopNotice(f, func() string { return "w" })
	n.update(func() bool { return false })
	n.wait(time.Millisecond)
	n.close()
	if did, _ := f.got(); len(did) != 0 {
		t.Errorf("did %v", did)
	}
}

// The words: what the stop is part of, then the stage's waits.
func TestTheStopsWords(t *testing.T) {
	s := serverStage{Left: []string{"answers being saved", "files being saved"}}
	for _, c := range []struct {
		kind string
		s    serverStage
		ok   bool
		want string
	}{
		{stopClosing, s, true, "ACTIVATE Studio is still closing its last window.\n\nWaiting for answers being saved, files being saved."},
		{stopRestart, s, true, "ACTIVATE Studio is restarting.\n\nWaiting for answers being saved, files being saved."},
		{stopReopen, serverStage{}, true, "ACTIVATE Studio is reopening.\n\nWaiting for the server to stop."},
		{stopRestart, serverStage{}, false, "ACTIVATE Studio is restarting.\n\nWaiting for the server to stop."},
		{stopClosing, serverStage{}, false, "ACTIVATE Studio is still closing its last window.\n\nWaiting for the last window to close."},
	} {
		if got := stopWords(c.kind, c.s, c.ok); got != c.want {
			t.Errorf("%s %v: %q", c.kind, c.ok, got)
		}
	}
}

// A Restart asked for in the window that takes longer than noticeAfter
// shows the start page's stopping words from the stage, following it; once
// the next server starts, its state stands.
func TestARestartFromTheWindowSaysWhatItWaitsFor(t *testing.T) {
	shortNotice(t, 100*time.Millisecond)
	data := t.TempDir()
	os.MkdirAll(filepath.Join(data, "run"), 0o755)
	b, _ := json.Marshal(serverStage{PID: os.Getpid(), Began: time.Now(), Left: []string{"files being saved"}})
	os.WriteFile(stageFile(data), b, 0o644)
	a := &App{cfg: Config{DataDir: data}, proxy: &Proxy{}}
	a.state = ShellState{Phase: "ready"}
	var during []ShellState
	a.whileStopping(stopRestart, func() {
		time.Sleep(250 * time.Millisecond)
		during = append(during, a.State())
		b, _ := json.Marshal(serverStage{PID: os.Getpid(), Began: time.Now(), Left: []string{}})
		os.WriteFile(stageFile(data), b, 0o644)
		time.Sleep(400 * time.Millisecond)
		during = append(during, a.State())
	})
	if len(during) != 2 || during[0].Phase != "stopping" || during[0].Message != "ACTIVATE Studio is restarting.\n\nWaiting for files being saved." {
		t.Fatalf("during the stop: %+v", during)
	}
	if during[1].Message != "ACTIVATE Studio is restarting.\n\nWaiting for the server to stop." {
		t.Errorf("once the stage changed: %+v", during[1])
	}
	a.onServerEvent(ServerEvent{Kind: "starting", Port: 1})
	time.Sleep(400 * time.Millisecond)
	if s := a.State(); s.Phase != "starting" {
		t.Errorf("after the next start: %+v", s)
	}

	// A quick stop shows nothing.
	a.state = ShellState{Phase: "ready"}
	a.whileStopping(stopRestart, func() { time.Sleep(20 * time.Millisecond) })
	time.Sleep(150 * time.Millisecond)
	if s := a.State(); s.Phase != "ready" {
		t.Errorf("a quick stop showed %+v", s)
	}
}

// Wails picks X11 where the session does not say Wayland (its frontend.go,
// NewFrontend); the small window starts GTK first and must pick the same.
func TestTheSmallWindowPicksTheDisplayAsWailsDoes(t *testing.T) {
	cases := []struct{ backend, session, want string }{
		{"", "", "x11"},
		{"", "unspecified", "x11"},
		{"", "x11", "x11"},
		{"", "wayland", ""},
		{"wayland", "", "wayland"},
		{"x11", "wayland", "x11"},
	}
	for _, c := range cases {
		t.Setenv("GDK_BACKEND", c.backend)
		t.Setenv("XDG_SESSION_TYPE", c.session)
		if c.backend == "" {
			os.Unsetenv("GDK_BACKEND")
		}
		if c.session == "" {
			os.Unsetenv("XDG_SESSION_TYPE")
		}
		gdkBackendAsWails()
		if got := os.Getenv("GDK_BACKEND"); got != c.want {
			t.Errorf("GDK_BACKEND=%q XDG_SESSION_TYPE=%q: got %q, want %q", c.backend, c.session, got, c.want)
		}
	}
}

// portRunner stands in for the server runner, at a port.
type portRunner struct {
	mu   sync.Mutex
	port int
}

func (r *portRunner) Run()           {}
func (r *portRunner) Restart(string) {}
func (r *portRunner) Retry()         {}
func (r *portRunner) Stop()          {}
func (r *portRunner) Port() int      { r.mu.Lock(); defer r.mu.Unlock(); return r.port }

// Settings, General, Port: the page tells the window the Studio moves
// (StudioMoved), and the server stops and exits to be started on the new
// port. A stop that takes longer than noticeAfter says what it waits for,
// as a Restart's does, until the next server starts; a quick one shows
// nothing; one that never ends is said to have failed.
func TestAPortMoveSaysWhatItWaitsFor(t *testing.T) {
	shortNotice(t, 100*time.Millisecond)
	data := t.TempDir()
	os.MkdirAll(filepath.Join(data, "run"), 0o755)
	b, _ := json.Marshal(serverStage{PID: os.Getpid(), Began: time.Now(), Left: []string{"files being saved"}})
	os.WriteFile(stageFile(data), b, 0o644)
	a := &App{cfg: Config{DataDir: data}, proxy: &Proxy{}, sup: &portRunner{port: 4180}}
	a.state = ShellState{Phase: "ready"}
	br := &Bridge{app: a}
	if ok, err := br.StudioMoved(4190, "#view=settings"); !ok || err != nil {
		t.Fatalf("StudioMoved: %v %v", ok, err)
	}
	time.Sleep(300 * time.Millisecond)
	if s := a.State(); s.Phase != "stopping" || s.Message != "ACTIVATE Studio is restarting.\n\nWaiting for files being saved." {
		t.Fatalf("during the stop: %+v", s)
	}
	a.onServerEvent(ServerEvent{Kind: "starting", Port: 4190})
	time.Sleep(400 * time.Millisecond)
	if s := a.State(); s.Phase != "starting" {
		t.Errorf("after the next start: %+v", s)
	}

	// A quick one shows nothing.
	a.state = ShellState{Phase: "ready"}
	br.StudioMoved(4200, "")
	a.onServerEvent(ServerEvent{Kind: "starting", Port: 4200})
	a.onServerEvent(ServerEvent{Kind: "ready", Port: 4200})
	time.Sleep(250 * time.Millisecond)
	if s := a.State(); s.Phase != "ready" {
		t.Errorf("a quick move showed %+v", s)
	}

	// One whose server never starts again.
	was := moveLimit
	moveLimit = 300 * time.Millisecond
	t.Cleanup(func() { moveLimit = was })
	br.StudioMoved(4210, "")
	time.Sleep(600 * time.Millisecond)
	if s := a.State(); s.Phase != "failed" || s.Message != "ACTIVATE Studio did not restart on port 4210." {
		t.Errorf("a move that never ended: %+v", s)
	}
}

// A move whose stop runs past noticeAfter shows the start page, which
// opens the Studio by itself once the server answers, as the shell does
// then: both open the place the move asked for, so whichever goes last the
// window is there. The start page had kept the page's old place, and the
// install check once ended there (#view=library for #view=settings). A
// Restart's start page keeps the page's own place, as before.
func TestAMoveShowsTheStartPageAtThePlaceItAskedFor(t *testing.T) {
	shortNotice(t, 50*time.Millisecond)
	var mu sync.Mutex
	var ran []string
	took := func() []string { mu.Lock(); defer mu.Unlock(); return append([]string(nil), ran...) }
	a := &App{cfg: Config{DataDir: t.TempDir(), StartOrigin: "http://127.0.0.1:1"}, proxy: &Proxy{}, sup: &portRunner{port: 4180}, localPort: 2}
	a.ranJS = func(js string) { mu.Lock(); ran = append(ran, js); mu.Unlock() }
	a.state = ShellState{Phase: "ready"}
	if ok, err := (&Bridge{app: a}).StudioMoved(4190, "#view=settings"); !ok || err != nil {
		t.Fatalf("StudioMoved: %v %v", ok, err)
	}
	time.Sleep(300 * time.Millisecond)
	a.onServerEvent(ServerEvent{Kind: "starting", Port: 4190})
	a.onServerEvent(ServerEvent{Kind: "ready", Port: 4190})
	got := took()
	if len(got) != 2 {
		t.Fatalf("ran %d scripts: %q", len(got), got)
	}
	if want := `"http://127.0.0.1:1/__shell/", "#view=settings"`; !strings.Contains(got[0], want) {
		t.Errorf("the start page does not keep the place the move asked for: %s", got[0])
	}
	if want := `"http://127.0.0.1:2/#view=settings"`; !strings.Contains(got[1], want) {
		t.Errorf("the shell does not open it: %s", got[1])
	}

	mu.Lock()
	ran = nil
	mu.Unlock()
	a.whileStopping(stopRestart, func() { time.Sleep(300 * time.Millisecond) })
	if got := took(); len(got) != 1 || !strings.Contains(got[0], `"http://127.0.0.1:1/__shell/", ""`) {
		t.Errorf("a Restart's start page: %q", got)
	}
}
