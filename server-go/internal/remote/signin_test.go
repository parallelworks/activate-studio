package remote

import (
	"context"
	"sync/atomic"
	"testing"
	"time"
)

// A terminal left at a password prompt, or one whose login shares
// nothing in the end, never brings the master up: WatchSignIn looks often
// for the first minutes, then seldom, for as long as the terminal is open,
// and a sign-in after that is still seen at its next look.
func TestWatchSignInLooksSeldomAfterAWhile(t *testing.T) {
	was := [...]time.Duration{signInLook, signInOften, signInSeldom}
	wasLook := lookMaster
	var looks atomic.Int32
	var live atomic.Bool
	signInLook, signInOften, signInSeldom = 10*time.Millisecond, 200*time.Millisecond, 400*time.Millisecond
	lookMaster = func(string) bool { looks.Add(1); return live.Load() }
	t.Cleanup(func() {
		signInLook, signInOften, signInSeldom = was[0], was[1], was[2]
		lookMaster = wasLook
	})
	p := New(Options{IndexBase: t.TempDir(), Getenv: func(string) string { return "" }})
	p.socks = func(string, string) string { return "/nowhere/master.sock" }
	site, err := SSHSite("ada@box.example.com", 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan struct{})
	go func() { p.WatchSignIn(ctx, site); close(done) }()
	time.Sleep(1200 * time.Millisecond)
	// About 20 in the first 200 ms and then one each 400 ms: 23 or so.
	// Looking every 10 ms throughout would be 120.
	if n := looks.Load(); n < 3 || n > 35 {
		t.Fatalf("%d looks in 1.2 s", n)
	}
	live.Store(true)
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("a sign-in after the first minutes was not seen")
	}
}
