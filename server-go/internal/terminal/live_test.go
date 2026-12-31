//go:build !windows

package terminal

import (
	"bytes"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"golang.org/x/net/websocket"

	"github.com/parallelworks/activate-studio/server-go/internal/app"
	"github.com/parallelworks/activate-studio/server-go/internal/platform"
)

// liveBed is a Studio's terminal routes on a test server, attached to an
// app as Register does.
type liveBed struct {
	t   *testing.T
	s   *Routes
	a   *app.App
	srv *httptest.Server
}

func newLiveBed(t *testing.T) *liveBed {
	t.Helper()
	if _, err := os.Stat("/bin/sh"); err != nil {
		t.Skip("no /bin/sh")
	}
	t.Setenv("SHELL", "/bin/sh")
	a := &app.App{Log: slog.Default()}
	s := &Routes{
		a:          a,
		viewer:     func(*http.Request) (*platform.Viewer, error) { return &platform.Viewer{}, nil },
		key:        func(*platform.Viewer) (string, error) { return "", nil },
		sameOrigin: func(*http.Request) bool { return true },
	}
	s.attach(a)
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/terminal/socket", s.socket)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return &liveBed{t: t, s: s, a: a, srv: srv}
}

// liveShell is one page's terminal.
type liveShell struct {
	t   *testing.T
	ws  *websocket.Conn
	out bytes.Buffer
	// exit is the exit frame's payload once one came.
	exit string
}

func (b *liveBed) open() *liveShell {
	b.t.Helper()
	ws, err := websocket.Dial("ws"+strings.TrimPrefix(b.srv.URL, "http")+"/api/terminal/socket?kind=local", "", b.srv.URL)
	if err != nil {
		b.t.Fatalf("dial: %v", err)
	}
	b.t.Cleanup(func() { ws.Close() })
	ws.PayloadType = websocket.BinaryFrame
	return &liveShell{t: b.t, ws: ws}
}

func (l *liveShell) send(s string) {
	l.t.Helper()
	if _, err := l.ws.Write(append([]byte{frameInput}, s...)); err != nil {
		l.t.Fatalf("write: %v", err)
	}
}

// until reads the page's frames, answering pings as a browser does, until
// the output holds mark, or an exit frame came where mark is "".
func (l *liveShell) until(mark string) {
	l.t.Helper()
	_ = l.ws.SetReadDeadline(time.Now().Add(20 * time.Second))
	for {
		if mark != "" && strings.Contains(l.out.String(), mark) {
			return
		}
		var b []byte
		if err := websocket.Message.Receive(l.ws, &b); err != nil {
			l.t.Fatalf("read: %v, waiting for %q in %q", err, mark, l.out.String())
		}
		if len(b) == 0 {
			continue
		}
		switch b[0] {
		case frameOutput:
			l.out.Write(b[1:])
		case frameExit:
			l.exit = string(b[1:])
			if mark == "" {
				return
			}
			l.t.Fatalf("the shell ended waiting for %q: %q", mark, l.out.String())
		}
	}
}

// counts waits until the open terminals are open and inUse.
func (b *liveBed) counts(open, inUse int) {
	b.t.Helper()
	end := time.Now().Add(10 * time.Second)
	for {
		o, n, _ := b.a.Terminals()
		if o == open && n == inUse {
			return
		}
		if time.Now().After(end) {
			b.t.Fatalf("open %d, in use %d; want %d, %d", o, n, open, inUse)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// An open terminal is in use while a program it started is in front of
// its shell: an automatic update waits for it and says why, and once the
// program ends, and then the shell, the terminal stops counting.
func TestAnOpenTerminalCountsWhileAProgramRuns(t *testing.T) {
	b := newLiveBed(t)
	b.counts(0, 0)
	sh := b.open()
	sh.send("printf 'SHELL_%s\\n' ready\n")
	sh.until("SHELL_ready")
	b.counts(1, 0)
	if w := b.a.BusyWith(); len(w) != 0 || b.a.Busy() {
		t.Fatalf("an update waits for %q with only a prompt", w)
	}
	sh.send("printf 'CAT_%s\\n' ready; cat\n")
	sh.until("CAT_ready")
	b.counts(1, 1)
	if w := b.a.BusyWith(); !slices.Equal(w, []string{runningWords}) || !b.a.Busy() {
		t.Fatalf("an update waits for %q with a program running", w)
	}
	sh.send("\x04")
	sh.send("printf 'BACK_%s\\n' here\n")
	sh.until("BACK_here")
	b.counts(1, 0)
	sh.send("exit\n")
	sh.until("")
	b.counts(0, 0)
}

// A terminal stops counting once its page goes: closed, or gone without a
// word (a laptop asleep), which no longer answers the server's pings. It is
// then still open but not in use, and in use again once it answers.
func TestATerminalWhosePageWentAwayStopsCounting(t *testing.T) {
	b := newLiveBed(t)
	b.s.pingEvery = 50 * time.Millisecond
	b.s.live.silentFor = 500 * time.Millisecond

	closed := b.open()
	closed.send("printf 'CAT_%s\\n' ready; cat\n")
	closed.until("CAT_ready")
	b.counts(1, 1)
	closed.ws.Close()
	b.counts(0, 0)

	asleep := b.open()
	asleep.send("printf 'CAT_%s\\n' ready; cat\n")
	asleep.until("CAT_ready")
	// Nothing reads the socket now, so no ping is answered.
	b.counts(1, 0)
	// Awake: a read answers the pings that came meanwhile, and those after.
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = asleep.ws.SetReadDeadline(time.Now().Add(20 * time.Second))
		var got []byte
		_ = websocket.Message.Receive(asleep.ws, &got)
	}()
	b.counts(1, 1)
	asleep.ws.Close()
	<-done
	b.counts(0, 0)
}

// When the Studio stops, every open terminal's page is told, so the pane
// can say the Studio restarted rather than only that the connection closed.
func TestAStopIsSaidInEveryOpenTerminal(t *testing.T) {
	b := newLiveBed(t)
	one, two := b.open(), b.open()
	for _, sh := range []*liveShell{one, two} {
		sh.send("printf 'SHELL_%s\\n' ready\n")
		sh.until("SHELL_ready")
	}
	b.counts(2, 0)
	b.s.live.tellStopped("restart")
	for _, sh := range []*liveShell{one, two} {
		sh.until("")
		if sh.exit != `{"code":null,"studio":"restart"}` {
			t.Fatalf("exit frame %q", sh.exit)
		}
	}
	if got := string(stoppedExit("SIGTERM")); got != `{"code":null,"studio":"stop"}` {
		t.Fatalf("a stop says %q", got)
	}
}

// A stop does not wait on a page that takes nothing while its program
// prints (a laptop asleep): its socket's writer is stuck until its write
// deadline, so every open terminal is told side by side, and the stop goes
// on after about a second whatever they did.
func TestAStopDoesNotWaitForAPageThatTakesNothing(t *testing.T) {
	b := newLiveBed(t)
	stuck, other := b.open(), b.open()
	for _, sh := range []*liveShell{stuck, other} {
		sh.send("printf 'SHELL_%s\\n' ready\n")
		sh.until("SHELL_ready")
	}
	// The program prints and nothing reads its page, until the buffers
	// between them are full and the writer waits.
	stuck.send("yes printing-to-nobody\n")
	time.Sleep(2 * time.Second)
	began := time.Now()
	b.s.live.tellStopped("restart")
	if took := time.Since(began); took > 2500*time.Millisecond {
		t.Fatalf("the stop waited %s for a page that takes nothing", took)
	}
	other.until("")
	if other.exit != `{"code":null,"studio":"restart"}` {
		t.Fatalf("the other terminal was told %q", other.exit)
	}
}
