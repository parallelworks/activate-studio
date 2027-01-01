package terminal

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/net/websocket"
)

// takingPty takes what is written to it and says nothing until closed.
type takingPty struct {
	mu     sync.Mutex
	took   strings.Builder
	closed chan struct{}
	once   sync.Once
}

func (p *takingPty) Read([]byte) (int, error) { <-p.closed; return 0, io.EOF }
func (p *takingPty) Write(b []byte) (int, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.took.Write(b)
}
func (p *takingPty) Close() error         { p.once.Do(func() { close(p.closed) }); return nil }
func (p *takingPty) Resize(winsize) error { return nil }
func (p *takingPty) Wait() int            { <-p.closed; return 0 }
func (p *takingPty) Kill()                { p.Close() }
func (p *takingPty) String() string       { p.mu.Lock(); defer p.mu.Unlock(); return p.took.String() }

// A paste into a shell over the shared connection that goes through to
// the shell is heard on that connection, as the shell's output is: a
// paste that holds a slow link's queue, with no echo, keeps a query beside
// it from being taken for dead.
func TestWhatIsTypedIntoTheShellIsHeard(t *testing.T) {
	pty := &takingPty{closed: make(chan struct{})}
	var moved atomic.Int32
	s := &Routes{}
	served := make(chan struct{})
	srv := httptest.NewServer(websocket.Server{
		Handshake: func(*websocket.Config, *http.Request) error { return nil },
		Handler: func(ws *websocket.Conn) {
			defer close(served)
			in, _ := readFrames(ws)
			heard := new(atomic.Int64)
			s.serve(ws, in, pty, false, heard, func() { moved.Add(1) })
		},
	})
	defer srv.Close()
	ws, err := websocket.Dial("ws"+strings.TrimPrefix(srv.URL, "http"), "", srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ws.Write(append([]byte{frameInput}, "pasted text"...)); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 200 && moved.Load() == 0; i++ {
		time.Sleep(10 * time.Millisecond)
	}
	if moved.Load() == 0 || pty.String() != "pasted text" {
		t.Fatalf("moved %d times, the shell took %q", moved.Load(), pty.String())
	}
	ws.Close()
	pty.Close()
	<-served
}
