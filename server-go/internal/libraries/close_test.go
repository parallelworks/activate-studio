package libraries

import (
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"
)

// Close waits for the probes and counts running in the background, which
// write library-caps.json, and none starts after it.
func TestCloseWaitsForTheBackgroundWork(t *testing.T) {
	dir := t.TempDir()
	r := New(Options{KBRoot: filepath.Join(dir, "kb"), IndexBase: filepath.Join(dir, "ix")})
	var done atomic.Bool
	if !r.background(func() {
		time.Sleep(100 * time.Millisecond)
		done.Store(true)
	}) {
		t.Fatal("no background work before Close")
	}
	if !r.Close(5*time.Second) || !done.Load() {
		t.Fatal("Close returned while a probe still ran")
	}
	if r.background(func() {}) {
		t.Error("a probe started after Close")
	}
	r.mu.Lock()
	r.countInBackgroundLocked(filepath.Join(dir, "tree"))
	n := len(r.counting)
	r.mu.Unlock()
	if n != 0 {
		t.Error("a count that did not start is still marked as counting")
	}
}
