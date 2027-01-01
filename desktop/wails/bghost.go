package main

// The background server of the Windows app, as the Mac app's LaunchAgent is:
// the Studio's server keeps running when the window closes, and the window
// opened again attaches to it. It is the app's own program started with
// --background (at login from the Run key the installers write, or by the
// window when none is running): no window, a Supervisor that starts the
// server, starts it again on exit 75 and 76 and, after a crash, after a
// pause that doubles to a minute (studio-run.sh's loop), and a control socket
// in the data folder's name the window and --stop talk to.
//
// One background server per data folder: it holds run\server.lock, and a
// second one started while it runs finds the lock taken and exits. The
// socket speaks lines: the server writes a hello (its pid and program) on
// every connection; then "watch" streams the Supervisor's events, the last
// one first, "retry" and "restart <reason>" pass to the Supervisor, and
// "stop" ends the server and the background server with it, answering once
// the server has ended; "stop install" (Setup) also closes the windows
// watching it, since Setup replaces the program they run.
//
// The window (hostServer) is a serverRunner like the Mac's launcherServer:
// it starts the background server when none answers, follows its events,
// and leaves it running when it closes. A background server running another
// copy's program (an install moved with install.ps1 -Dest) is stopped and
// this copy's started in its place, as the Mac launcher hands over from an
// older copy.

import (
	"bufio"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
)

// hostSocketPath is the background server's control socket for a data
// folder, in the temporary folder: a socket path is limited to about a
// hundred characters. On Windows it is the user's own Temp folder rather
// than %TEMP%, which a Remote Desktop host can make one per session: the
// same person's sessions share the data folder, so they share its
// background server.
func hostSocketPath(dataDir string) string {
	dir := os.Getenv("XDG_RUNTIME_DIR")
	if dir == "" && runtime.GOOS == "windows" {
		if l := os.Getenv("LOCALAPPDATA"); l != "" {
			dir = filepath.Join(l, "Temp")
		}
	}
	if dir == "" {
		dir = os.TempDir()
	}
	sum := sha256.Sum256([]byte(dataDir))
	return filepath.Join(dir, fmt.Sprintf("activate-studio-server-%x.sock", sum[:6]))
}

// hostMsg is one line on the control socket.
type hostMsg struct {
	Kind    string `json:"kind"` // hello, starting, ready, failed, relaunch, stopped, ok, error
	Port    int    `json:"port,omitempty"`
	Reason  string `json:"reason,omitempty"`
	RetryOf string `json:"retryOf,omitempty"`
	Message string `json:"message,omitempty"`
	PID     int    `json:"pid,omitempty"`
	Exe     string `json:"exe,omitempty"`
}

func msgOf(e ServerEvent) hostMsg {
	return hostMsg{Kind: e.Kind, Port: e.Port, Reason: e.Reason, RetryOf: e.RetryOf, Message: e.Message}
}

func (m hostMsg) event() ServerEvent {
	return ServerEvent{Kind: m.Kind, Port: m.Port, Reason: m.Reason, RetryOf: m.RetryOf, Message: m.Message}
}

// --- the background server ----------------------------------------------

// serverHost serves the control socket for a Supervisor.
type serverHost struct {
	sup serverRunner
	exe string
	l   net.Listener

	mu       sync.Mutex
	last     *ServerEvent
	watchers map[chan ServerEvent]bool
	conns    map[net.Conn]bool
	closed   bool
	stopWhy  string // "install" when Setup stopped it
}

func newServerHost(l net.Listener, exe string) *serverHost {
	return &serverHost{l: l, exe: exe, watchers: map[chan ServerEvent]bool{}, conns: map[net.Conn]bool{}}
}

// event is the Supervisor's Events: kept for a window that attaches later,
// and passed to every window watching. A watcher that does not keep up (its
// window hung) is dropped; it attaches again when it can.
func (h *serverHost) event(e ServerEvent) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.last = &e
	for ch := range h.watchers {
		select {
		case ch <- e:
		default:
			delete(h.watchers, ch)
			close(ch)
		}
	}
}

// serve answers the socket until close.
func (h *serverHost) serve() {
	for {
		c, err := h.l.Accept()
		if err != nil {
			return
		}
		h.mu.Lock()
		if h.closed {
			h.mu.Unlock()
			c.Close()
			return
		}
		h.conns[c] = true
		h.mu.Unlock()
		go h.answer(c)
	}
}

func writeMsg(c net.Conn, m hostMsg) error {
	b, _ := json.Marshal(m)
	_ = c.SetWriteDeadline(time.Now().Add(5 * time.Second))
	_, err := c.Write(append(b, '\n'))
	return err
}

func (h *serverHost) answer(c net.Conn) {
	defer func() {
		h.mu.Lock()
		delete(h.conns, c)
		h.mu.Unlock()
		c.Close()
	}()
	if writeMsg(c, hostMsg{Kind: "hello", PID: os.Getpid(), Exe: h.exe}) != nil {
		return
	}
	_ = c.SetReadDeadline(time.Now().Add(10 * time.Second))
	line, err := bufio.NewReader(c).ReadString('\n')
	if err != nil {
		return
	}
	_ = c.SetReadDeadline(time.Time{})
	cmd, arg, _ := strings.Cut(strings.TrimSpace(line), " ")
	switch cmd {
	case "watch":
		h.watch(c)
	case "retry":
		h.sup.Retry()
		_ = writeMsg(c, hostMsg{Kind: "ok"})
	case "restart":
		if arg == "" {
			arg = "relaunch"
		}
		h.sup.Restart(arg)
		_ = writeMsg(c, hostMsg{Kind: "ok"})
	case "stop":
		// The server and everything it started end before the answer; the
		// background server exits once Run has returned (runServerHost),
		// which closes this connection.
		h.mu.Lock()
		h.stopWhy = arg
		h.mu.Unlock()
		h.sup.Stop()
		_ = writeMsg(c, hostMsg{Kind: "stopped"})
		h.waitClosed(c)
	default:
		_ = writeMsg(c, hostMsg{Kind: "error", Message: "unknown request " + cmd})
	}
}

// watch streams events to one window, the last one first, until it goes or
// the background server ends.
func (h *serverHost) watch(c net.Conn) {
	ch := make(chan ServerEvent, 64)
	h.mu.Lock()
	if h.last != nil {
		ch <- *h.last
	}
	if h.closed {
		close(ch)
	} else {
		h.watchers[ch] = true
	}
	h.mu.Unlock()
	// The window closing its end shows as a read that returns.
	gone := make(chan struct{})
	go func() {
		buf := make([]byte, 64)
		for {
			if _, err := c.Read(buf); err != nil {
				close(gone)
				return
			}
		}
	}()
	for {
		select {
		case e, ok := <-ch:
			if !ok {
				return
			}
			if writeMsg(c, msgOf(e)) != nil {
				return
			}
		case <-gone:
			h.mu.Lock()
			if h.watchers[ch] {
				delete(h.watchers, ch)
				close(ch)
			}
			h.mu.Unlock()
			return
		}
	}
}

// waitClosed holds a stop's connection until the background server ends, so
// the end of it tells --stop the program has let go of its files.
func (h *serverHost) waitClosed(c net.Conn) {
	buf := make([]byte, 64)
	for {
		if _, err := c.Read(buf); err != nil {
			return
		}
	}
}

// close ends the socket: watchers get what is left and then the end of the
// connection, which tells a window the background server has gone.
func (h *serverHost) close(final hostMsg) {
	h.mu.Lock()
	h.closed = true
	for ch := range h.watchers {
		if final.Kind != "" {
			select {
			case ch <- final.event():
			default:
			}
		}
		delete(h.watchers, ch)
		close(ch)
	}
	h.mu.Unlock()
	_ = h.l.Close()
	// What the watchers had queued is written before their connections go.
	time.Sleep(200 * time.Millisecond)
	h.mu.Lock()
	for c := range h.conns {
		c.Close()
	}
	h.mu.Unlock()
}

// stoppedMsg is the last word to the windows once the server is stopped,
// carrying why ("install" and "uninstall" close them).
func (h *serverHost) stoppedMsg() hostMsg {
	h.mu.Lock()
	defer h.mu.Unlock()
	return hostMsg{Kind: "stopped", Reason: h.stopWhy}
}

// runServerHost is the program started with --background: the server for
// cfg's data folder until it is stopped or an update replaces the app. The
// exit status is 0 also when another background server already runs.
func runServerHost(cfg Config, exe string) int {
	runDir := filepath.Join(cfg.DataDir, "run")
	if err := os.MkdirAll(runDir, 0o755); err != nil {
		return 1
	}
	lock, err := os.OpenFile(filepath.Join(runDir, "server.lock"), os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		return 1
	}
	defer lock.Close()
	if !lockFile(lock) {
		return 0
	}
	sock := hostSocketPath(cfg.DataDir)
	_ = os.Remove(sock)
	l, err := net.Listen("unix", sock)
	if err != nil {
		hostLog(cfg.DataDir, "the background server could not listen on %s: %v", sock, err)
		return 1
	}
	defer os.Remove(sock)
	pidFile := filepath.Join(runDir, "server.pid")
	_ = os.WriteFile(pidFile, []byte(strconv.Itoa(os.Getpid())+"\n"), 0o644)
	defer os.Remove(pidFile)

	h := newServerHost(l, exe)
	var relaunch bool
	sup := &Supervisor{
		Tree:        cfg.Tree,
		RunScript:   cfg.RunScript,
		Node:        cfg.Node,
		Script:      filepath.Join(cfg.AppDir, "server", "dist", "main.js"),
		GoServer:    cfg.GoServer,
		SemanticMap: cfg.SemanticMap,
		AppDir:      cfg.AppDir,
		DataDir:     cfg.DataDir,
		KBRoot:      cfg.KBRoot,
		KeepAlive:   true,
		Events: func(e ServerEvent) {
			if e.Kind == "relaunch" {
				relaunch = true
			}
			h.event(e)
		},
	}
	h.sup = sup
	hostLog(cfg.DataDir, "the background server started (pid %d)", os.Getpid())
	// Windows: the session's end stops the server from here, the first of
	// the app's programs Windows asks (sessionend_windows.go); a window
	// waits for that end.
	if err := shutDownFirst(); err != nil {
		hostLog(cfg.DataDir, "the background server's place in the sign-out order could not be set: %v", err)
	}
	if w, err := watchSessionEnd(sessionEnd{
		reason: func() string { return sessionReason(false, stageFile(cfg.DataDir)) },
		end:    sup.endSession,
		log:    func(m string) { hostLog(cfg.DataDir, "%s", m) },
	}); err != nil {
		hostLog(cfg.DataDir, "the window that hears a sign-out could not be made: %v", err)
	} else if w != nil {
		defer w.close()
	}
	go h.serve()
	h.sup.Run()
	final := h.stoppedMsg()
	if relaunch {
		// The window quits on the relaunch event itself; the update's
		// helper waits for both to end.
		final = hostMsg{}
		hostLog(cfg.DataDir, "the background server ends for the update")
	} else {
		hostLog(cfg.DataDir, "the background server stopped")
	}
	h.close(final)
	return 0
}

// hostLog adds a line to the server's log, where the window's own lines go.
func hostLog(dataDir, format string, args ...any) {
	dir := filepath.Join(dataDir, "logs")
	_ = os.MkdirAll(dir, 0o755)
	f, err := os.OpenFile(filepath.Join(dir, "studio.log"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return
	}
	defer f.Close()
	fmt.Fprintf(f, "%s shell: %s\n", time.Now().Format(time.RFC3339), fmt.Sprintf(format, args...))
}

// --- the window's side ----------------------------------------------------

// hostServer follows the background server for the window.
type hostServer struct {
	sock string
	exe  string
	// start starts the background server (startServerHost); wait waits for
	// a process to end, or for the timeout (waitPID).
	start  func() error
	wait   func(pid int, timeout time.Duration) bool
	events func(ServerEvent)
	// attachFor is how long a background server just started has to answer.
	attachFor time.Duration

	mu      sync.Mutex
	port    int
	stopped bool
	conn    net.Conn
	// left is closed when the connection in conn ends; nil before the
	// first. ending: the session is ending (endSession).
	left   chan struct{}
	ending bool
	// running: Run's loop runs (endSession starts it again).
	running bool
	wake    chan string
	done    chan struct{}
}

func newHostServer(dataDir, exe string, start func() error, wait func(int, time.Duration) bool, events func(ServerEvent)) *hostServer {
	return &hostServer{sock: hostSocketPath(dataDir), exe: exe, start: start, wait: wait, events: events,
		attachFor: 30 * time.Second, wake: make(chan string, 1), done: make(chan struct{})}
}

func (h *hostServer) Port() int { h.mu.Lock(); defer h.mu.Unlock(); return h.port }

func (h *hostServer) isStopped() bool { h.mu.Lock(); defer h.mu.Unlock(); return h.stopped }

func (h *hostServer) isEnding() bool { h.mu.Lock(); defer h.mu.Unlock(); return h.ending }

// endSession: the session ends (sessionend.go). The background server stops
// the server itself, first in the order Windows ends programs in; the window
// waits for its connection to end (the server stopped, or the background
// server gone), or for sessionEndLimit, and starts no background server
// again, nor shows the page what the background server says meanwhile.
func (h *hostServer) endSession() {
	h.mu.Lock()
	h.ending = true
	left := h.left
	h.mu.Unlock()
	if left == nil {
		return
	}
	select {
	case <-left:
	case <-time.After(sessionEndLimit):
	}
	// Windows may end this process once the handler returns, but the
	// session can still go on: a person who presses Cancel on the screen
	// that names the apps keeping Windows from signing out stays signed
	// in, with the background server's server already stopped. A window
	// still running sessionResume later follows a background server again,
	// starting it where it is gone.
	go func() {
		time.Sleep(sessionResume)
		h.mu.Lock()
		resume := h.ending && !h.stopped
		h.ending = false
		again := resume && !h.running
		h.mu.Unlock()
		if again {
			go h.Run()
		}
	}()
}

// sessionResume: how long after its session's end a window that is still
// running goes back to following the background server.
var sessionResume = 10 * time.Second

// dial connects to the background server and reads its hello.
func (h *hostServer) dial() (net.Conn, *bufio.Reader, hostMsg, error) {
	c, err := net.DialTimeout("unix", h.sock, 2*time.Second)
	if err != nil {
		return nil, nil, hostMsg{}, err
	}
	r := bufio.NewReader(c)
	_ = c.SetReadDeadline(time.Now().Add(5 * time.Second))
	m, err := readMsg(r)
	_ = c.SetReadDeadline(time.Time{})
	if err != nil || m.Kind != "hello" {
		c.Close()
		if err == nil {
			err = errors.New("the background server did not say hello")
		}
		return nil, nil, hostMsg{}, err
	}
	return c, r, m, nil
}

func readMsg(r *bufio.Reader) (hostMsg, error) {
	line, err := r.ReadString('\n')
	if err != nil {
		return hostMsg{}, err
	}
	var m hostMsg
	if err := json.Unmarshal([]byte(line), &m); err != nil {
		return hostMsg{}, err
	}
	return m, nil
}

// longPath is a path written out in full: on Windows, a short (8.3) name's
// long one (bghost_windows.go); elsewhere the path itself.
var longPath = func(p string) string { return p }

// sameProgram: two paths name the same program (Windows paths match whatever
// their case, and a short name its long one).
func sameProgram(a, b string) bool {
	a, b = filepath.Clean(longPath(a)), filepath.Clean(longPath(b))
	if runtime.GOOS == "windows" {
		return strings.EqualFold(a, b)
	}
	return a == b
}

// attach connects to the background server of this copy, starting it when
// none answers, and stopping one of another copy's first.
func (h *hostServer) attach() (net.Conn, *bufio.Reader, error) {
	started := false
	deadline := time.Time{}
	replaced := 0
	for {
		if h.isStopped() {
			return nil, nil, errors.New("stopped")
		}
		c, r, hello, err := h.dial()
		if err == nil && !sameProgram(hello.Exe, h.exe) {
			// Another copy's: stopped, and this one's started below. One
			// that will not stop is said, rather than asked forever.
			if replaced++; replaced > 2 {
				c.Close()
				return nil, nil, fmt.Errorf("the background server of %s (pid %d) did not stop", hello.Exe, hello.PID)
			}
			_ = writeLine(c, "stop")
			drain(c, stopStaged+5*time.Second)
			c.Close()
			if hello.PID > 0 && h.wait != nil {
				h.wait(hello.PID, 15*time.Second)
			}
			continue
		}
		if err == nil {
			return c, r, nil
		}
		if !started {
			if serr := h.start(); serr != nil {
				return nil, nil, fmt.Errorf("the background server did not start: %w", serr)
			}
			started = true
			deadline = time.Now().Add(h.attachFor)
		}
		if time.Now().After(deadline) {
			return nil, nil, fmt.Errorf("the background server did not answer: %w", err)
		}
		select {
		case <-h.done:
			return nil, nil, errors.New("stopped")
		case <-time.After(100 * time.Millisecond):
		}
	}
}

func writeLine(c net.Conn, s string) error {
	_ = c.SetWriteDeadline(time.Now().Add(5 * time.Second))
	_, err := c.Write([]byte(s + "\n"))
	return err
}

// drain reads c until it ends or the timeout passes.
func drain(c net.Conn, timeout time.Duration) {
	_ = c.SetReadDeadline(time.Now().Add(timeout))
	buf := make([]byte, 256)
	for {
		if _, err := c.Read(buf); err != nil {
			return
		}
	}
}

// Run follows the background server until Stop. Its events reach the window
// as the Supervisor's would; the first launch's are all "launch" until the
// Studio answers, since the start page is showing whatever the server was
// doing when the window attached.
func (h *hostServer) Run() {
	h.mu.Lock()
	h.running = true
	h.mu.Unlock()
	defer func() {
		h.mu.Lock()
		h.running = false
		h.mu.Unlock()
	}()
	launching := true
	reason := ""
	for {
		if h.isEnding() {
			return
		}
		c, r, err := h.attach()
		if h.isStopped() {
			if c != nil {
				c.Close()
			}
			return
		}
		if err != nil {
			h.events(ServerEvent{Kind: "failed", Port: h.Port(), Message: "The Studio's server did not start: " + err.Error()})
			select {
			case reason = <-h.wake:
				continue
			case <-h.done:
				return
			}
		}
		if writeLine(c, "watch") != nil {
			c.Close()
			continue
		}
		h.mu.Lock()
		h.conn = c
		left := make(chan struct{})
		h.left = left
		h.mu.Unlock()
		ended := ""
		for {
			m, err := readMsg(r)
			if err != nil {
				break
			}
			e := m.event()
			if launching {
				e.Reason, e.RetryOf = "launch", ""
			} else if reason != "" && e.Kind == "ready" {
				// A window attached again after the background server went:
				// the page loads again from the one now answering.
				e.Reason = reason
			}
			if e.Kind == "ready" {
				launching, reason = false, ""
				h.mu.Lock()
				h.port = e.Port
				h.mu.Unlock()
			}
			if e.Kind == "stopped" || e.Kind == "relaunch" {
				ended = e.Kind
			}
			if e.Kind == "stopped" && (e.Reason == "install" || e.Reason == "uninstall") {
				// Setup is replacing the app, or the uninstaller removing
				// it: the window closes, as it does for an update, rather
				// than say the server was stopped.
				ended = "relaunch"
				msg := "Installing ACTIVATE Studio…"
				if e.Reason == "uninstall" {
					msg = "Uninstalling ACTIVATE Studio…"
				}
				e = ServerEvent{Kind: "closing", Message: msg}
			} else if e.Kind == "stopped" {
				// Stopped from elsewhere (--stop): the window says so and
				// starts it again only on Try Again.
				e = ServerEvent{Kind: "failed", Port: e.Port, Message: "The Studio's background server was stopped."}
			}
			if !h.isEnding() {
				h.events(e)
			}
		}
		c.Close()
		h.mu.Lock()
		h.conn = nil
		close(left)
		h.mu.Unlock()
		if h.isStopped() || ended == "relaunch" || h.isEnding() {
			return
		}
		if ended == "stopped" {
			select {
			case reason = <-h.wake:
				continue
			case <-h.done:
				return
			}
		}
		// Gone without a word (ended by Task Manager, a crash): started
		// again, and the page reloads once it answers.
		h.events(ServerEvent{Kind: "starting", Port: h.Port(), Reason: "away"})
		reason = "back"
	}
}

// ask sends a request to the background server and waits for the answer.
func (h *hostServer) ask(req string) error {
	c, r, _, err := h.dial()
	if err != nil {
		return err
	}
	defer c.Close()
	if err := writeLine(c, req); err != nil {
		return err
	}
	_ = c.SetReadDeadline(time.Now().Add(10 * time.Second))
	m, err := readMsg(r)
	if err != nil {
		return err
	}
	if m.Kind == "error" {
		return errors.New(m.Message)
	}
	return nil
}

func (h *hostServer) poke(reason string) {
	select {
	case h.wake <- reason:
	default:
	}
}

// Retry: the background server tries again, or, gone or stopped, is started
// again.
func (h *hostServer) Retry() {
	if h.ask("retry") != nil {
		h.poke("retry")
	}
}

func (h *hostServer) Restart(reason string) {
	if h.ask("restart "+reason) != nil {
		h.poke(reason)
	}
}

// Stop stops following; the background server keeps running, as the Mac's
// does when its window closes.
func (h *hostServer) Stop() {
	h.mu.Lock()
	defer h.mu.Unlock()
	if !h.stopped {
		h.stopped = true
		close(h.done)
		if h.conn != nil {
			h.conn.Close()
		}
	}
}

// stopHost ends the background server at sock and waits until its program
// has ended: File, Stop Background Server, and --stop, which the installers
// and the uninstallers run. why "install" or "uninstall" also closes its
// windows. False
// when none answered.
func stopHost(sock, why string, wait func(int, time.Duration) bool) bool {
	h := &hostServer{sock: sock}
	c, _, hello, err := h.dial()
	if err != nil {
		return false
	}
	defer c.Close()
	if writeLine(c, strings.TrimSpace("stop "+why)) != nil {
		return false
	}
	// The answer comes once the server has ended, and the connection ends
	// with the background server: up to the server's staged stop
	// (stopStaged, 30 s) and a moment more.
	drain(c, stopStaged+5*time.Second)
	if hello.PID > 0 && wait != nil {
		wait(hello.PID, 15*time.Second)
	}
	return true
}
