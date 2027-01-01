package remote

import (
	"context"
	"errors"
	"os/exec"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// On a site reached only through sessions of its own (pw ssh), a call
// over what is open goes on a session open already, busy or not, and
// never opens one.
func TestOverOpenOpensNoSession(t *testing.T) {
	var spawns atomic.Int32
	p := New(Options{Getenv: func(string) string { return "" }, IndexBase: t.TempDir(), Spawn: func(site, key, command string) *exec.Cmd {
		spawns.Add(1)
		return exec.Command("bash", "-c", command)
	}})
	t.Cleanup(p.Shutdown)
	ctx := context.Background()
	if _, err := p.OverOpen(ctx, "a-cluster", "k", []string{"echo", "x"}, 10*time.Second, nil); !errors.Is(err, ErrNotOpen) {
		t.Fatalf("with none open: %v", err)
	}
	if n := spawns.Load(); n != 0 {
		t.Fatalf("%d sessions opened for it", n)
	}
	if _, err := p.Run(ctx, "a-cluster", "k", []string{"echo", "x"}, 10*time.Second); err != nil {
		t.Fatal(err)
	}
	busy := make(chan error, 1)
	go func() {
		_, err := p.Run(ctx, "a-cluster", "k", []string{"sleep", "1"}, 10*time.Second)
		busy <- err
	}()
	time.Sleep(200 * time.Millisecond)
	r, err := p.OverOpen(ctx, "a-cluster", "k", []string{"echo", "on it"}, 10*time.Second, nil)
	if err != nil || strings.TrimSpace(r.Stdout) != "on it" {
		t.Fatalf("over the open session: %+v %v", r, err)
	}
	if err := <-busy; err != nil {
		t.Fatal(err)
	}
	if n := spawns.Load(); n != 1 {
		t.Fatalf("%d sessions opened, want the one", n)
	}
	if _, err := p.OverOpen(ctx, "a-cluster", "k", []string{"cat"}, 10*time.Second, strings.NewReader("in")); !errors.Is(err, ErrNotOpen) {
		t.Fatalf("with input: %v", err)
	}
}
