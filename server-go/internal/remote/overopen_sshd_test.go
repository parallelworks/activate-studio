//go:build !windows

package remote

import (
	"context"
	"errors"
	"net"
	"os"
	"strings"
	"testing"
	"time"
)

// A call over what is open rides on the shared master and signs in
// nowhere: with no master it starts nothing, over a live one it runs, and
// where the socket answers but is no master ssh does not connect by
// itself.
func TestOverOpenSignsInNowhere(t *testing.T) {
	s := startSSHD(t)
	ctx := context.Background()
	if _, err := s.p.OverOpen(ctx, s.site, "", []string{"echo", "x"}, 10*time.Second, nil); !errors.Is(err, ErrNotOpen) {
		t.Fatalf("with no master: %v", err)
	}
	if _, err := s.p.SubsystemOverOpen(s.site, "sftp"); !errors.Is(err, ErrNotOpen) {
		t.Fatalf("sftp with no master: %v", err)
	}
	if n := s.signIns(); n != 0 {
		t.Fatalf("%d sign-ins with no master", n)
	}
	s.shareUp()
	before := s.signIns()
	r, err := s.p.OverOpen(ctx, s.site, "", []string{"echo", "over it"}, 10*time.Second, nil)
	if err != nil || strings.TrimSpace(r.Stdout) != "over it" {
		t.Fatalf("over the master: %+v %v", r, err)
	}
	s.endMaster(true)
	// Something answers at the master's socket that is no master.
	sock := s.p.sockFor(s.site, "")
	os.Remove(sock)
	l, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			c.Close()
		}
	}()
	if _, err := s.p.OverOpen(ctx, s.site, "", []string{"echo", "x"}, 10*time.Second, nil); !errors.Is(err, ErrNotOpen) {
		t.Fatalf("with no master behind the socket: %v", err)
	}
	time.Sleep(300 * time.Millisecond)
	if n := s.signIns(); n != before {
		t.Fatalf("sign-ins: %d, want %d", n, before)
	}
}
