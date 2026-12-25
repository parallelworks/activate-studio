package remote

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// A pool shut down (the Studio stopping) waits for a warm-up under way,
// which then opens no shared connection, and starts none after: nothing of
// it is left to write (ssh's socket folder) or connect once the Studio has
// stopped.
func TestShutdownWaitsForAWarmAndStartsNone(t *testing.T) {
	run := filepath.Join(t.TempDir(), "run")
	os.MkdirAll(run, 0o700)
	env := map[string]string{"XDG_RUNTIME_DIR": run}
	var mu sync.Mutex
	var asked []string
	checking, release := make(chan struct{}), make(chan struct{})
	p := New(Options{Getenv: func(k string) string { return env[k] }, IndexBase: t.TempDir(),
		SSHLocal: func(args []string, _ time.Duration) LocalResult {
			mu.Lock()
			asked = append(asked, strings.Join(args, " "))
			mu.Unlock()
			if strings.Contains(strings.Join(args, " "), "-O check") {
				close(checking)
				<-release
			}
			return LocalResult{Code: 255}
		}})
	site, err := SSHSite("ada@far.example.com", 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	wait := p.Warm(site)
	<-checking
	stopped := make(chan struct{})
	go func() { p.Shutdown(); close(stopped) }()
	select {
	case <-stopped:
		t.Error("Shutdown returned while a warm-up was still asking ssh")
	case <-time.After(100 * time.Millisecond):
	}
	close(release)
	<-stopped
	if got := wait(); got != "off" {
		t.Errorf("the warm-up under way ended %q, want off", got)
	}
	mu.Lock()
	n := len(asked)
	for _, a := range asked {
		if strings.Contains(a, "-N -f") {
			t.Errorf("a shared connection was opened while the pool shut down: %s", a)
		}
	}
	mu.Unlock()
	// After it, a warm-up asks nothing and makes no socket folder.
	os.RemoveAll(filepath.Join(run, "activate-studio"))
	if got := p.Warm(site)(); got != "off" {
		t.Errorf("a warm-up after Shutdown: %q, want off", got)
	}
	mu.Lock()
	if len(asked) != n {
		t.Errorf("ssh asked after Shutdown: %q", asked[n:])
	}
	mu.Unlock()
	if _, err := os.Stat(filepath.Join(run, "activate-studio")); !os.IsNotExist(err) {
		t.Errorf("the socket folder was made after Shutdown: %v", err)
	}
}
