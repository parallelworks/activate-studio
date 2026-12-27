package main

// The server's stop on Windows against a stand-in server, this test binary:
// it answers HTTP on PORT, reads its stdin to the end, then writes a stage as
// the server does ("answers being saved"), takes STUDIO_FAKE_STOP_MS and
// exits 0. It leaves marks in STUDIO_DATA_DIR: var (it was given
// STUDIO_STOP_ON_STDIN=1), eof (its stdin ended) and stopped (it ended by
// itself). The session's messages are sent to the hidden window by the test,
// as Windows would send them; a sign-out by a person is not run here.

import (
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

func TestMain(m *testing.M) {
	switch {
	case os.Getenv("STUDIO_FAKE_PIPE_SERVER") == "1":
		fakePipeServer()
		return
	case os.Getenv("STUDIO_FAKE_SLEEPER") == "1":
		time.Sleep(time.Minute)
		return
	}
	os.Exit(m.Run())
}

func fakePipeServer() {
	data := os.Getenv("STUDIO_DATA_DIR")
	mark := func(name string) {
		_ = os.WriteFile(filepath.Join(data, name), []byte(time.Now().Format(time.RFC3339Nano)), 0o644)
	}
	if os.Getenv(stopOnStdinEnv) == "1" {
		mark("var")
	}
	l, err := net.Listen("tcp", "127.0.0.1:"+os.Getenv("PORT"))
	if err != nil {
		os.Exit(9)
	}
	go http.Serve(l, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, `{"version":"fake"}`) }))
	_, _ = io.Copy(io.Discard, os.Stdin)
	mark("eof")
	if st := os.Getenv(stageEnv); st != "" {
		pid := os.Getpid()
		b, _ := json.Marshal(serverStage{PID: pid, Server: strconv.Itoa(pid) + ".0", Began: time.Now(), Left: []string{"answers being saved"}})
		_ = os.WriteFile(st, b, 0o644)
	}
	ms, _ := strconv.Atoi(os.Getenv("STUDIO_FAKE_STOP_MS"))
	time.Sleep(time.Duration(ms) * time.Millisecond)
	mark("stopped")
	os.Exit(0)
}

func testPort(t *testing.T) int {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	return l.Addr().(*net.TCPAddr).Port
}

func marked(dir, name string) bool { _, err := os.Stat(filepath.Join(dir, name)); return err == nil }

func answers(port int) bool {
	r, err := http.Get(fmt.Sprintf("http://127.0.0.1:%d/api/version", port))
	if err != nil {
		return false
	}
	r.Body.Close()
	return r.StatusCode == http.StatusOK
}

func waitAnswers(t *testing.T, port int) {
	t.Helper()
	for end := time.Now().Add(20 * time.Second); !answers(port); time.Sleep(50 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("the stand-in did not answer")
		}
	}
}

// standInCommand is the stand-in server on port, marking in data.
func standInCommand(t *testing.T, data string, port int, extra ...string) *exec.Cmd {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(self)
	cmd.Env = append(os.Environ(), "STUDIO_FAKE_PIPE_SERVER=1", "STUDIO_DATA_DIR="+data, "PORT="+strconv.Itoa(port))
	cmd.Env = append(cmd.Env, extra...)
	return cmd
}

// startInheritingChild starts a long-lived process the way code outside Go's
// exec can: inheritance on and no handle list, so it gets a copy of every
// handle of this process that may be inherited. WebView2's processes, or a
// terminal a library starts, could be started so.
func startInheritingChild(t *testing.T) {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	line, _ := windows.UTF16PtrFromString(`"` + self + `"`)
	os.Setenv("STUDIO_FAKE_SLEEPER", "1")
	defer os.Unsetenv("STUDIO_FAKE_SLEEPER")
	var si windows.StartupInfo
	si.Cb = uint32(unsafe.Sizeof(si))
	var pi windows.ProcessInformation
	if err := windows.CreateProcess(nil, line, nil, nil, true, windows.CREATE_NO_WINDOW, nil, nil, &si, &pi); err != nil {
		t.Fatal(err)
	}
	windows.CloseHandle(pi.Thread)
	t.Cleanup(func() {
		windows.TerminateProcess(pi.Process, 1)
		windows.WaitForSingleObject(pi.Process, 5000)
		windows.CloseHandle(pi.Process)
	})
}

// The stop pipe's handles cannot be inherited; Go's own os.Pipe makes
// handles that can, which is why the stop does not use it.
func TestTheStopPipeIsNotInherited(t *testing.T) {
	r, w, err := stopPipe()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	defer w.Close()
	if inherited(windows.Handle(w.Fd())) || inherited(windows.Handle(r.Fd())) {
		t.Fatal("the stop pipe can be inherited")
	}
	gr, gw, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer gr.Close()
	defer gw.Close()
	if !inherited(windows.Handle(gw.Fd())) {
		t.Log("os.Pipe's handles cannot be inherited on this Go; the stop pipe is kept all the same")
	}
}

// A long-lived process started with inheritance on, while the server runs,
// does not keep the server from stopping: the pipe's end reaches it at once.
// With a pipe whose write end can be inherited (os.Pipe), the same process
// holds the pipe open and the server hears nothing until that process ends.
func TestALongLivedChildDoesNotKeepTheServerRunning(t *testing.T) {
	t.Run("stop pipe", func(t *testing.T) {
		data := t.TempDir()
		port := testPort(t)
		cmd := standInCommand(t, data, port, stageEnv+"="+filepath.Join(data, "stage.json"))
		p, err := startServerProcess(cmd, filepath.Join(data, "stage.json"))
		if err != nil {
			t.Fatal(err)
		}
		defer p.close()
		go func() { cmd.Wait(); p.exited() }()
		waitAnswers(t, port)
		if !marked(data, "var") {
			t.Fatal("the server was not given " + stopOnStdinEnv + "=1")
		}
		startInheritingChild(t)
		start := time.Now()
		p.stop()
		took := time.Since(start)
		if !marked(data, "stopped") {
			t.Fatalf("the server was ended after %v, not stopped by its pipe", took)
		}
		if code := cmd.ProcessState.ExitCode(); code != 0 {
			t.Fatalf("exit %d", code)
		}
		if took >= stopNoStage {
			t.Fatalf("the stop took %v", took)
		}
		t.Logf("stopped in %v with a long-lived inheriting process running", took.Round(time.Millisecond))
	})
	t.Run("inheritable pipe", func(t *testing.T) {
		data := t.TempDir()
		port := testPort(t)
		r, w, err := os.Pipe()
		if err != nil {
			t.Fatal(err)
		}
		cmd := standInCommand(t, data, port)
		cmd.Stdin = r
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		r.Close()
		defer cmd.Process.Kill()
		waitAnswers(t, port)
		startInheritingChild(t)
		w.Close()
		time.Sleep(2 * time.Second)
		if marked(data, "eof") {
			t.Fatal("the server heard the end although another process holds a copy of the write end")
		}
		t.Log("with an inheritable write end, a process started with inheritance on keeps the pipe open")
	})
}

// sessionHarness is a Supervisor running the stand-in, with the hidden
// window a window process makes.
type sessionHarness struct {
	sup    *Supervisor
	data   string
	port   int
	events chan ServerEvent
	watch  *sessionWatch
}

func newSessionHarness(t *testing.T, stopMS int) *sessionHarness {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("STUDIO_FAKE_PIPE_SERVER", "1")
	t.Setenv("STUDIO_FAKE_STOP_MS", strconv.Itoa(stopMS))
	h := &sessionHarness{data: t.TempDir(), events: make(chan ServerEvent, 64)}
	h.sup = &Supervisor{GoServer: self, AppDir: t.TempDir(), DataDir: h.data, Pause: 100 * time.Millisecond,
		Events: func(e ServerEvent) { h.events <- e }}
	go h.sup.Run()
	t.Cleanup(h.sup.Stop)
	for deadline := time.After(30 * time.Second); h.port == 0; {
		select {
		case e := <-h.events:
			if e.Kind == "ready" {
				h.port = e.Port
			}
		case <-deadline:
			t.Fatal("the stand-in did not start")
		}
	}
	h.watch, err = watchSessionEnd(sessionEnd{
		reason: func() string { return sessionReason(false, stageFile(h.data)) },
		end:    h.sup.endSession,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(h.watch.close)
	return h
}

const endSessionLogoff = 0x80000000

func (h *sessionHarness) send(msg, wparam uintptr) uintptr {
	r, _, _ := procSendMessageW.Call(h.watch.hwnd, msg, wparam, endSessionLogoff)
	return r
}

// A sign-out another program cancels after the query: the window agreed and
// said why it would wait, the cancel takes the reason away, and the server
// keeps running and stops by its pipe when the window later closes.
func TestACancelledSignOutLeavesTheServerRunning(t *testing.T) {
	h := newSessionHarness(t, 300)
	if r := h.send(wmQueryEndSession, 0); r != 1 {
		t.Fatalf("the query was answered %d", r)
	}
	if got := blockReasonOf(h.watch.hwnd); got != "Stopping the server." {
		t.Fatalf("reason %q", got)
	}
	h.send(wmEndSession, 0)
	if got := blockReasonOf(h.watch.hwnd); got != "" {
		t.Fatalf("the reason stayed after the cancel: %q", got)
	}
	time.Sleep(time.Second)
	if marked(h.data, "eof") || !answers(h.port) {
		t.Fatal("the server stopped after a cancelled sign-out")
	}
	h.sup.Stop()
	if !marked(h.data, "stopped") {
		t.Fatal("the later close did not stop the server by its pipe")
	}
}

// A sign-out that goes ahead: the handler returns only once the server has
// stopped, and the reason says what the stop waits for meanwhile.
func TestASignOutStopsTheServerBeforeItsHandlerReturns(t *testing.T) {
	h := newSessionHarness(t, 1500)
	if r := h.send(wmQueryEndSession, 0); r != 1 {
		t.Fatalf("the query was answered %d", r)
	}
	seen := make(chan string, 1)
	go func() {
		time.Sleep(900 * time.Millisecond)
		seen <- blockReasonOf(h.watch.hwnd)
	}()
	start := time.Now()
	h.send(wmEndSession, 1)
	took := time.Since(start)
	if !marked(h.data, "stopped") {
		t.Fatalf("the handler returned after %v, before the server stopped", took)
	}
	if took < 1500*time.Millisecond || took >= stopStaged {
		t.Fatalf("the handler took %v", took)
	}
	if got := <-seen; got != "Waiting for answers being saved." {
		t.Fatalf("the reason during the stop was %q", got)
	}
	if got := blockReasonOf(h.watch.hwnd); got != "" {
		t.Fatalf("the reason stayed: %q", got)
	}
	t.Logf("the handler returned %v after the end, with the server stopped", took.Round(time.Millisecond))
}

// The background server is asked before the window (0x280, Windows'
// default) when Windows ends the session.
func TestTheBackgroundServerIsAskedFirst(t *testing.T) {
	if err := shutDownFirst(); err != nil {
		t.Fatal(err)
	}
	var level, flags uint32
	if err := windows.GetProcessShutdownParameters(&level, &flags); err != nil {
		t.Fatal(err)
	}
	if level != shutdownLevelHost || level <= 0x280 {
		t.Fatalf("level %#x", level)
	}
}
