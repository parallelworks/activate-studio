package main

import (
	"strings"
	"testing"
	"time"
)

// One shell per data folder: a second launch shows the first's window, and
// once the first has gone (its lock dropped while the second waited, as
// Windows can take a moment to drop it) the second becomes the first.
// Where there are no Unix-domain sockets (Wine), the first still opens and
// holds the folder, and the second says the first did not answer.
func TestOneShellPerDataFolder(t *testing.T) {
	t.Setenv("XDG_RUNTIME_DIR", t.TempDir())
	data := t.TempDir()
	shown := make(chan struct{}, 4)
	first, other, err := acquireInstance(data, func() { shown <- struct{}{} })
	if err != nil || other || first == nil {
		t.Fatalf("first: %v %v %v", first, other, err)
	}
	if first.sock == nil {
		second, other, err := acquireInstance(data, func() {})
		if second != nil || other || err == nil || !strings.Contains(err.Error(), "did not answer") {
			t.Fatalf("second, with no socket to reach the first: %v %v %v", second, other, err)
		}
		first.Release()
		t.Skip("no Unix-domain sockets here: the bring-forward is not tested")
	}
	second, other, err := acquireInstance(data, func() {})
	if err != nil || !other || second != nil {
		t.Fatalf("second while the first runs: %v %v %v", second, other, err)
	}
	select {
	case <-shown:
	case <-time.After(5 * time.Second):
		t.Fatal("the first was not asked to show its window")
	}

	// The first stops answering but keeps its lock a moment longer.
	_ = first.sock.Close()
	go func() {
		time.Sleep(500 * time.Millisecond)
		first.Release()
	}()
	third, other, err := acquireInstance(data, func() {})
	if err != nil || other || third == nil {
		t.Fatalf("after the first went: %v %v %v", third, other, err)
	}
	third.Release()
}
