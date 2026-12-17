package index

import (
	"context"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/memlimit"
)

// A pass stopped while the rest of the Studio held the memory waits for
// room, showing it, and reads on once there is; with no room for
// memoryWait in all, the index fails saying what holds the memory.
func TestWaitForMemory(t *testing.T) {
	oldWait, oldPause, oldRoom, oldBeside, oldUsed := memoryWait, memoryPause, roomForIndex, roomBesideServices, memoryUsed
	t.Cleanup(func() {
		memoryWait, memoryPause, roomForIndex, roomBesideServices, memoryUsed = oldWait, oldPause, oldRoom, oldBeside, oldUsed
	})
	var beside atomic.Uint64
	roomBesideServices = func() uint64 { return beside.Load() }
	memoryPause = 20 * time.Millisecond
	memoryUsed = func() memlimit.Usage { return memlimit.Usage{Studio: 900 << 20, At: time.Now()} }
	var room atomic.Uint64
	roomForIndex = func() uint64 { return room.Load() }
	ix := &Indexer{Log: NewLog(t.TempDir())}
	c := &jobCtx{ix: ix, rec: &jobRec{pub: &IndexJob{ID: 1, Kind: "build"}}, ctx: context.Background()}
	stop := memlimit.Stop{Total: 1000 << 20, RSS: 100 << 20, Limit: 1 << 30}

	var shown string
	go func() { time.Sleep(200 * time.Millisecond); room.Store(indexNeed) }()
	start := time.Now()
	if err := c.waitForMemory(stop, 1, "reading the documents", func(s string) { shown = s }); err != nil {
		t.Fatal(err)
	}
	if d := time.Since(start); d < 200*time.Millisecond {
		t.Fatalf("read on after %v, before there was room", d)
	}
	if !strings.HasPrefix(shown, "waiting for memory: the rest of the Studio held 900 MiB") {
		t.Fatalf("shown %q", shown)
	}

	// Pages and other work hold the room, for longer than memoryWait:
	// that ends, so it waits on.
	room.Store(0)
	beside.Store(indexNeed)
	memoryWait = 100 * time.Millisecond
	go func() { time.Sleep(400 * time.Millisecond); room.Store(indexNeed) }()
	if err := c.waitForMemory(memlimit.Stop{Cause: memlimit.CauseRoom}, 1, "reading the documents", func(string) {}); err != nil {
		t.Fatalf("waiting on others' work: %v", err)
	}

	// The computer short of memory while the Studio holds much: it waits.
	var yield atomic.Bool
	yield.Store(true)
	memoryUsed = func() memlimit.Usage { return memlimit.Usage{Yield: yield.Load(), At: time.Now()} }
	go func() { time.Sleep(200 * time.Millisecond); yield.Store(false) }()
	start = time.Now()
	if err := c.waitForMemory(memlimit.Stop{Cause: memlimit.CauseComputer}, 1, "reading the documents", func(string) {}); err != nil || time.Since(start) < 200*time.Millisecond {
		t.Fatalf("computer short: %v after %v", err, time.Since(start))
	}

	// The server and its services alone leave too little: it fails.
	room.Store(0)
	beside.Store(0)
	err := c.waitForMemory(stop, 1, "reading the documents", func(string) {})
	if err == nil || !strings.Contains(err.Error(), "the server and its services hold") {
		t.Fatalf("no room beside the services: %v", err)
	}
}
