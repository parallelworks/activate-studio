package pwcode

import (
	"context"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"testing"
)

// A request whose connection was not made (nothing listens on the socket,
// or there is no socket) is NotSent: nothing of it went out. One whose
// connection was made and then closed, before an answer, is not.
func TestNotSentOnlyWhereTheConnectionWasNotMade(t *testing.T) {
	dir, err := os.MkdirTemp("", "pwn")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	refused := filepath.Join(dir, "refused.sock")
	l, err := net.Listen("unix", refused)
	if err != nil {
		t.Fatal(err)
	}
	// A daemon that ended leaves its socket behind.
	l.(*net.UnixListener).SetUnlinkOnClose(false)
	l.Close()
	reset := filepath.Join(dir, "reset.sock")
	rl, err := net.Listen("unix", reset)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { rl.Close() })
	go func() {
		for {
			c, err := rl.Accept()
			if err != nil {
				return
			}
			b := make([]byte, 1)
			c.Read(b)
			c.Close()
		}
	}()
	for _, tc := range []struct {
		name, sock string
		notSent    bool
	}{
		{"refused", refused, true},
		{"no socket", filepath.Join(dir, "none.sock"), true},
		{"closed after it was taken", reset, false},
	} {
		s := New(newPlatform(t, map[string]string{"PW_CODE_SOCKET": tc.sock}))
		_, err := s.Local().Call(context.Background(), http.MethodPost, "/v1/sessions/s1/messages", map[string]any{"text": "hi"}, 0)
		if err == nil || NotSent(err) != tc.notSent {
			t.Errorf("%s: %v, NotSent %v", tc.name, err, NotSent(err))
		}
	}
}
