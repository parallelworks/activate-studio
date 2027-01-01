//go:build !windows

package pwcode

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// quietDaemon is a daemon on a socket of its own that does as mode says
// with each request it reads: "silent" takes it and answers nothing (as
// SIGSTOP leaves a daemon), "reset" closes the connection, "error" answers
// 500, "slow" answers after 200 ms, and "answer" answers. conns counts the
// connections it took.
type quietDaemon struct {
	t     *testing.T
	sock  string
	mode  atomic.Value
	conns atomic.Int32
	mu    sync.Mutex
	l     net.Listener
	held  chan struct{}
}

func newQuietDaemon(t *testing.T, mode string) *quietDaemon {
	t.Helper()
	dir, err := os.MkdirTemp("", "pwq")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	d := &quietDaemon{t: t, sock: filepath.Join(dir, "d.sock"), held: make(chan struct{})}
	d.mode.Store(mode)
	d.listen()
	t.Cleanup(func() {
		close(d.held)
		d.mu.Lock()
		d.l.Close()
		d.mu.Unlock()
	})
	return d
}

func (d *quietDaemon) listen() {
	l, err := net.Listen("unix", d.sock)
	if err != nil {
		d.t.Fatal(err)
	}
	d.mu.Lock()
	d.l = l
	d.mu.Unlock()
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			d.conns.Add(1)
			go d.serve(c)
		}
	}()
}

// restart is the daemon started again on the same socket, doing as mode
// says.
func (d *quietDaemon) restart(mode string) {
	d.mu.Lock()
	d.l.Close()
	d.mu.Unlock()
	os.Remove(d.sock)
	d.mode.Store(mode)
	d.listen()
}

func (d *quietDaemon) serve(c net.Conn) {
	defer c.Close()
	br := bufio.NewReader(c)
	for {
		req, err := http.ReadRequest(br)
		if err != nil {
			return
		}
		var code int
		var body any
		switch d.mode.Load() {
		case "silent":
			<-d.held
			return
		case "reset":
			return
		case "error":
			code, body = 500, map[string]any{"title": "broken"}
		case "slow":
			time.Sleep(200 * time.Millisecond)
			code, body = 200, map[string]any{"protocolVersion": 2, "version": "v", "pid": 4242, "sessions": 0, "platformHost": studioHost}
		default:
			code, body = 200, []any{}
			if req.URL.Path == "/v1/status" {
				body = map[string]any{"protocolVersion": 2, "version": "v", "pid": 4242, "sessions": 0, "platformHost": studioHost}
			}
		}
		b, _ := json.Marshal(body)
		res := &http.Response{StatusCode: code, ProtoMajor: 1, ProtoMinor: 1, Header: http.Header{"Content-Type": {"application/json"}},
			ContentLength: int64(len(b)), Body: io.NopCloser(bytes.NewReader(b))}
		if res.Write(c) != nil {
			return
		}
	}
}

// quietWaits makes the daemon's time to answer 300 ms, and so a mark's
// check 600 ms after it.
func quietWaits(t *testing.T) {
	t.Cleanup(TestWaits(300*time.Millisecond, time.Second))
}

func timed(f func()) time.Duration {
	start := time.Now()
	f()
	return time.Since(start)
}

// The first read of a daemon that takes a connection and answers nothing
// waits the daemon's time to answer, as before, and marks it silent. Each
// read the page makes after that is answered at once as a stall, and asks
// the daemon nothing.
func TestAPageReadOfASilentDaemonIsAnsweredAtOnce(t *testing.T) {
	quietWaits(t)
	d := newQuietDaemon(t, "silent")
	s := New(newPlatform(t, map[string]string{"PW_CODE_SOCKET": d.sock}))
	ctx := context.Background()
	if took := timed(func() {
		if st := s.Status(ctx, s.Local()); st != nil {
			t.Fatalf("status %v", st)
		}
	}); took < 250*time.Millisecond {
		t.Fatalf("the first read took %v, not the daemon's time to answer", took)
	}
	if !s.Silent(s.Local()) || !s.Silent(s.Account()) {
		t.Fatal("not kept as silent")
	}
	n := d.conns.Load()
	reads := map[string]func() error{
		"status":   func() error { _, err := s.statusOf(ctx, s.Local()); return err },
		"sessions": func() error { _, err := ListSessions(ctx, s.Local()); return err },
		"session":  func() error { _, err := GetSession(ctx, s.Local(), "s1"); return err },
		"bytes": func() error {
			_, err := s.Local().(ByteGetter).GetBytes(ctx, "/v1/sessions/s1/files/a.png", 10)
			return err
		},
	}
	for name, read := range reads {
		var err error
		if took := timed(func() { err = read() }); took > 100*time.Millisecond {
			t.Errorf("%s took %v", name, took)
		}
		if !Stalled(err) {
			t.Errorf("%s: %v, not a stall", name, err)
		}
	}
	if got := d.conns.Load(); got != n {
		t.Errorf("the daemon was asked %d times more", got-n)
	}
}

// Nothing asks a silent daemon on a timer. A page's read that finds the
// mark older than its check's time is itself answered at once, and one
// check of the daemon runs behind it; with no reads, nothing asks.
func TestASilentDaemonIsAskedAgainOnlyBehindAReadOnceItsMarkIsOld(t *testing.T) {
	quietWaits(t)
	d := newQuietDaemon(t, "silent")
	s := New(newPlatform(t, map[string]string{"PW_CODE_SOCKET": d.sock}))
	ctx := context.Background()
	s.Status(ctx, s.Local())
	n := d.conns.Load()
	time.Sleep(1500 * time.Millisecond)
	if got := d.conns.Load(); got != n {
		t.Fatalf("asked %d times with no read", got-n)
	}
	for until := time.Now().Add(2 * time.Second); time.Now().Before(until); time.Sleep(50 * time.Millisecond) {
		if took := timed(func() { ListSessions(ctx, s.Local()) }); took > 100*time.Millisecond {
			t.Fatalf("a read took %v", took)
		}
	}
	// A check every 600 ms after the last, each taking 300 ms: two or
	// three in two seconds of reads, not one for each of forty reads.
	if got := d.conns.Load() - n; got < 1 || got > 3 {
		t.Errorf("asked %d times in two seconds of reads", got)
	}
	if !s.Silent(s.Local()) {
		t.Error("a check that found it silent ended the mark")
	}
	// It answers again: the next check ends the mark, and reads go on. On a
	// busy machine a check may still run out of its 300 ms, and the next one
	// needs a read of its own.
	d.restart("answer")
	for until := time.Now().Add(20 * time.Second); s.Silent(s.Local()) && time.Now().Before(until); {
		ListSessions(ctx, s.Local())
		time.Sleep(20 * time.Millisecond)
	}
	if _, err := ListSessions(ctx, s.Local()); err != nil || s.Silent(s.Local()) {
		t.Fatalf("after it answered: %v, silent %v", err, s.Silent(s.Local()))
	}
}

// Only a daemon that takes the connection and does not answer in time is
// marked: not a refused socket, no socket, a connection reset, an answer
// that is an error, nor a read whose own caller went away before the
// daemon's time to answer (the page closed, or its own shorter deadline).
func TestOnlyNoAnswerInTimeMarksADaemonSilent(t *testing.T) {
	quietWaits(t)
	dir, err := os.MkdirTemp("", "pwq")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	stale := filepath.Join(dir, "stale.sock")
	l, err := net.Listen("unix", stale)
	if err != nil {
		t.Fatal(err)
	}
	l.(*net.UnixListener).SetUnlinkOnClose(false)
	l.Close()
	silent := newQuietDaemon(t, "silent").sock
	cancelled := func() (context.Context, context.CancelFunc) {
		ctx, cancel := context.WithCancel(context.Background())
		time.AfterFunc(100*time.Millisecond, cancel)
		return ctx, cancel
	}
	shorter := func() (context.Context, context.CancelFunc) {
		return context.WithTimeout(context.Background(), 100*time.Millisecond)
	}
	plain := func() (context.Context, context.CancelFunc) { return context.WithCancel(context.Background()) }
	for _, tc := range []struct {
		name, sock string
		ctx        func() (context.Context, context.CancelFunc)
	}{
		{"refused", stale, plain},
		{"no socket", filepath.Join(dir, "none.sock"), plain},
		{"reset", newQuietDaemon(t, "reset").sock, plain},
		{"an error answer", newQuietDaemon(t, "error").sock, plain},
		{"its caller went away", silent, cancelled},
		{"its caller's own shorter deadline", silent, shorter},
	} {
		s := New(newPlatform(t, map[string]string{"PW_CODE_SOCKET": tc.sock}))
		ctx, cancel := tc.ctx()
		s.Status(ctx, s.Local())
		ListSessions(ctx, s.Local())
		cancel()
		if s.Silent(s.Local()) {
			t.Errorf("%s: marked silent", tc.name)
		}
	}
}

// A daemon that answers its status in 200 ms, where the daemon's time to
// answer is 300 ms, asked by a caller that gives up sooner: with a wait of
// its own of 100 ms, or a deadline of its context's 100 ms away. Neither
// waited answerWait, so neither marks it silent; asked with the daemon's
// own time, it answers.
func TestAStatusAskedWithAShorterWaitDoesNotMarkADaemonSilent(t *testing.T) {
	quietWaits(t)
	d := newQuietDaemon(t, "slow")
	s := New(newPlatform(t, map[string]string{"PW_CODE_SOCKET": d.sock}))
	if _, err := s.Local().Call(context.Background(), http.MethodGet, "/v1/status", nil, 100*time.Millisecond); !Stalled(err) {
		t.Fatalf("a wait of 100 ms: %v", err)
	}
	if s.Silent(s.Local()) {
		t.Fatal("a wait of 100 ms marked it silent")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	if _, err := s.Local().Call(ctx, http.MethodGet, "/v1/status", nil, 0); err == nil {
		t.Fatal("a deadline 100 ms away: answered")
	}
	if s.Silent(s.Local()) {
		t.Fatal("a deadline 100 ms away marked it silent")
	}
	if st := s.Status(context.Background(), s.Local()); st == nil || s.Silent(s.Local()) {
		t.Fatalf("asked with its own time: %v, silent %v", st, s.Silent(s.Local()))
	}
}

// A daemon started again on the same socket while it is kept as silent:
// the page's reads are still answered at once, and the first action of a
// person's (a message, or a read marked Asked) asks it, and its answer
// ends the mark at once, so the page's next read goes through.
func TestAPersonsActionAsksASilentDaemonAndItsAnswerEndsTheMark(t *testing.T) {
	for _, action := range []string{"a message", "an asked read"} {
		t.Run(action, func(t *testing.T) {
			quietWaits(t)
			d := newQuietDaemon(t, "silent")
			s := New(newPlatform(t, map[string]string{"PW_CODE_SOCKET": d.sock}))
			ctx := context.Background()
			s.Status(ctx, s.Local())
			d.restart("answer")
			if _, err := ListSessions(ctx, s.Local()); !Stalled(err) {
				t.Fatalf("a page's read right after: %v", err)
			}
			var err error
			if action == "a message" {
				_, err = s.Local().Call(ctx, http.MethodPost, "/v1/sessions/s1/messages", map[string]string{"text": "hi"}, 0)
			} else {
				_, err = ListSessions(Asked(ctx), s.Local())
			}
			if err != nil || s.Silent(s.Local()) {
				t.Fatalf("the action: %v, silent %v", err, s.Silent(s.Local()))
			}
			if _, err := ListSessions(ctx, s.Local()); err != nil {
				t.Fatalf("the page's next read: %v", err)
			}
		})
	}
}

// With the check each connection carries outside tests (its status asked
// on it first), a daemon that takes a message's connection and does not
// answer its status in time is marked as well, and the page's reads are
// answered at once; started again, the next message goes, and ends it.
func TestTheCheckedConnectionMarksASilentDaemon(t *testing.T) {
	quietWaits(t)
	d := newQuietDaemon(t, "silent")
	s := checkedService(t, d.sock)
	ctx := context.Background()
	if _, err := s.Local().Call(ctx, http.MethodPost, "/v1/sessions/s1/messages", map[string]string{"text": "hi"}, 0); !Stalled(err) {
		t.Fatalf("the message: %v", err)
	}
	if !s.Silent(s.Local()) {
		t.Fatal("not kept as silent")
	}
	if took := timed(func() { GetSession(ctx, s.Local(), "s1") }); took > 100*time.Millisecond {
		t.Errorf("a page's read took %v", took)
	}
	d.restart("answer")
	if _, err := s.Local().Call(ctx, http.MethodPost, "/v1/sessions/s1/messages", map[string]string{"text": "again"}, 0); err != nil || s.Silent(s.Local()) {
		t.Fatalf("the next message: %v, silent %v", err, s.Silent(s.Local()))
	}
}

// Starting piko for a person whose daemon takes the connection and does
// not answer asks its status once, not again before saying so.
func TestEnsuringASilentDaemonAsksItOnce(t *testing.T) {
	quietWaits(t)
	d := newQuietDaemon(t, "silent")
	s := New(newPlatform(t, map[string]string{"PW_CODE_SOCKET": d.sock, "PW_CLI": "/bin/false"}))
	var err error
	took := timed(func() { _, err = s.EnsureDaemon(Asked(context.Background())) })
	if !Stalled(err) || d.conns.Load() != 1 || took > 550*time.Millisecond {
		t.Fatalf("%v after %v, asked %d times", err, took, d.conns.Load())
	}
}
