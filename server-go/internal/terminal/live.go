package terminal

import (
	"bufio"
	"io"
	"net"
	"net/http"
	"sync"
	"sync/atomic"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/app"
)

// The open terminals, everyone's on this server, for an update: an
// automatic one waits while one is in use (app.AddBusyAs), and Update now,
// Roll back and the other buttons that restart the Studio say first that
// they end (GET /api/updates/terminals, for those who may update only).
//
// A terminal is in use while a program it started is in front of its
// shell, which only a login shell on this computer can tell (shellInFront);
// any other is counted in use whenever it is open: on Windows, over ssh or
// pw ssh, and piko. A terminal counts from when its shell starts until its
// socket ends: the page closed it, the shell exited, or the page went away.
// A page that stops answering without closing (a laptop asleep, a network
// gone) is asked every pingEvery and is not counted in use once nothing has
// come from it for silentFor; it is still open, and counts again once it
// answers.

const (
	pingEvery = 30 * time.Second
	silentFor = 75 * time.Second
)

// attach has an automatic update wait while a terminal is in use, the
// buttons that restart the Studio count them first, and the pages hear
// of a stop.
func (s *Routes) attach(a *app.App) {
	a.AddBusyAs(runningWords, func() bool { return s.live.tally().running > 0 })
	a.AddBusyAs(unseenWords, func() bool { return s.live.tally().unseen > 0 })
	a.SetTerminals(s.live.count)
	a.OnStop("terminal: tell open terminals", func() int { s.live.tellStopped(a.StopReason()); return 0 })
}

// What Settings, Updates says an automatic update waits for.
const (
	runningWords = "a program running in an open terminal"
	unseenWords  = "an open terminal on another computer, with piko, or on Windows"
)

// liveTerm is one terminal's socket while its shell runs.
type liveTerm struct {
	ptmx      ptyProc
	shellHere bool
	// heard is when the page last sent anything, a pong included, in Unix
	// nanoseconds.
	heard *atomic.Int64
	// ended tells the page the Studio stopped (tellStopped).
	ended func(reason string)
}

// terminals is a server's open terminals.
type terminals struct {
	mu   sync.Mutex
	open map[*liveTerm]struct{}
	// silentFor and now are the package's own, but for tests.
	silentFor time.Duration
	now       func() time.Time
}

func (ts *terminals) add(l *liveTerm) (remove func()) {
	ts.mu.Lock()
	if ts.open == nil {
		ts.open = map[*liveTerm]struct{}{}
	}
	ts.open[l] = struct{}{}
	ts.mu.Unlock()
	return func() {
		ts.mu.Lock()
		delete(ts.open, l)
		ts.mu.Unlock()
	}
}

func (ts *terminals) list() []*liveTerm {
	ts.mu.Lock()
	defer ts.mu.Unlock()
	out := make([]*liveTerm, 0, len(ts.open))
	for l := range ts.open {
		out = append(out, l)
	}
	return out
}

// tally is the open terminals: open is every one; running is a shell on
// this computer with a program in front of it; unseen is one that cannot
// say (Windows, another computer, piko). Neither counts a page that has
// not answered for silentFor.
type tally struct{ open, running, unseen int }

func (ts *terminals) tally() tally {
	silent, now := silentFor, time.Now
	if ts.silentFor > 0 {
		silent = ts.silentFor
	}
	if ts.now != nil {
		now = ts.now
	}
	var t tally
	for _, l := range ts.list() {
		t.open++
		if now().Sub(time.Unix(0, l.heard.Load())) > silent {
			continue
		}
		switch {
		case !l.shellHere || !canTell(l.ptmx):
			t.unseen++
		case !shellInFront(l.ptmx):
			t.running++
		}
	}
	return t
}

// count is how many terminals are open, how many of them are in use, and
// how many of those the Studio cannot see into (unseen).
func (ts *terminals) count() (open, inUse, unseen int) {
	t := ts.tally()
	return t.open, t.running + t.unseen, t.unseen
}

// tellFor is how long a stop waits for the open terminals to be told: a
// page that takes nothing (a laptop asleep while its program prints)
// holds its socket's writer for up to its write deadline, and the stop
// goes on without it.
const tellFor = time.Second

// tellStopped tells every open terminal's page that the Studio is stopping
// (reason is app.StopReason: "restart" for a restart), so the pane says so
// instead of only that the connection closed, and says it again over the
// next shell it opens.
func (ts *terminals) tellStopped(reason string) {
	var wg sync.WaitGroup
	for _, l := range ts.list() {
		wg.Add(1)
		go func() {
			defer wg.Done()
			l.ended(reason)
		}()
	}
	done := make(chan struct{})
	go func() { wg.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(tellFor):
	}
}

// stoppedExit is the exit frame's payload sent at a stop: no code (a page
// from before says only that the shell ended), and
// studio "restart" or "stop".
func stoppedExit(reason string) []byte {
	if reason == "restart" {
		return []byte(`{"code":null,"studio":"restart"}`)
	}
	return []byte(`{"code":null,"studio":"stop"}`)
}

// hijacker reaches the connection under the server's response wrappers,
// which x/net/websocket asks for as an http.Hijacker. With heard, each read
// from the page, a pong included, sets heard to now: x/net/websocket
// answers pings and takes pongs without saying so.
type hijacker struct {
	http.ResponseWriter
	heard *atomic.Int64
}

func (h hijacker) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	c, brw, err := http.NewResponseController(h.ResponseWriter).Hijack()
	if err != nil || h.heard == nil {
		return c, brw, err
	}
	h.heard.Store(time.Now().UnixNano())
	brw.Reader = bufio.NewReader(heardReader{brw.Reader, h.heard})
	return c, brw, nil
}

type heardReader struct {
	r     io.Reader
	heard *atomic.Int64
}

func (h heardReader) Read(p []byte) (int, error) {
	n, err := h.r.Read(p)
	if n > 0 {
		h.heard.Store(time.Now().UnixNano())
	}
	return n, err
}
