package memlimit

import (
	"context"
	"log/slog"
	"os"
	"sync/atomic"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// gone reports whether process pid has exited.
func gone(pid int) bool {
	h, err := windows.OpenProcess(windows.SYNCHRONIZE, false, uint32(pid))
	if err != nil {
		return true
	}
	defer windows.CloseHandle(h)
	ev, _ := windows.WaitForSingleObject(h, 0)
	return ev == windows.WAIT_OBJECT_0
}

func kill(pid int) {
	if h, err := windows.OpenProcess(windows.PROCESS_TERMINATE, false, uint32(pid)); err == nil {
		windows.TerminateProcess(h, 1)
		windows.CloseHandle(h)
	}
}

// jobMemory is what the capped job's processes have committed now, and
// its peak (JOBOBJECT_MEMORY_USAGE_INFORMATION, class 28).
func jobMemory() (now, peak uint64, ok bool) {
	var info struct{ JobMemory, PeakJobMemoryUsed uint64 }
	err := windows.QueryInformationJobObject(studioJob, 28, uintptr(unsafe.Pointer(&info)), uint32(unsafe.Sizeof(info)), nil)
	return info.JobMemory, info.PeakJobMemoryUsed, err == nil
}

// sample keeps the most the capped job held, read every 5 ms, until done.
func sample(done <-chan struct{}, most *atomic.Uint64) {
	for {
		select {
		case <-done:
			return
		case <-time.After(5 * time.Millisecond):
		}
		if n, _, ok := jobMemory(); ok && n > most.Load() {
			most.Store(n)
		}
	}
}

// The server and what it starts run in a job the system caps at the
// limit: the Governor stops an indexing program before a service, a
// process whose parent exited still counts (it keeps the job) and is
// stopped, and no request for memory past the limit is ever granted.
func TestGovernJobCapsAndStops(t *testing.T) {
	if m := SelfRSS(); m == 0 {
		t.Fatal("own memory not read")
	}
	const limit = 400 << 20
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go Govern(ctx, limit, slog.New(slog.NewTextHandler(os.Stderr, nil)))
	deadline := time.Now().Add(2 * time.Second)
	for studioJob == 0 && time.Now().Before(deadline) {
		time.Sleep(50 * time.Millisecond)
	}
	if studioJob == 0 {
		t.Fatal("no job")
	}
	var most atomic.Uint64
	done := make(chan struct{})
	defer close(done)
	go sample(done, &most)
	phase := func(name string) {
		now, peak, _ := jobMemory()
		t.Logf("%s: job now %d MiB, peak %d MiB, most sampled %d MiB, cap %d MiB", name, now>>20, peak>>20, most.Load()>>20, capped.Load()>>20)
	}
	svc := startHog(t, 150, false)
	Mark(svc, Service)
	// The service holds its memory before the indexing program starts: two
	// programs asking at the same moment at the system's line are both
	// refused, whatever their order.
	time.Sleep(1500 * time.Millisecond)
	idx := startHog(t, 250, false)
	Mark(idx, Index)
	if !waitGone(idx, 6*time.Second) {
		t.Fatal("the indexing program was not stopped")
	}
	if gone(svc) {
		t.Fatal("the service was stopped before the indexing program, or with it")
	}
	phase("indexing program stopped")
	kill(svc)
	time.Sleep(2500 * time.Millisecond)
	orphan := startHog(t, 380, true)
	if !waitGone(orphan, 8*time.Second) {
		kill(orphan)
		t.Fatal("a process whose parent exited was not counted and stopped")
	}
	phase("orphan stopped")
	// One program asking for more than the whole limit at once: the
	// system refuses it, whatever the Governor saw.
	big := startHog(t, 600, false)
	if !waitGone(big, 8*time.Second) {
		kill(big)
		t.Fatal("a program asking past the limit kept running")
	}
	phase("big program stopped")
	if m := most.Load(); m > limit {
		t.Fatalf("the capped job held %d MiB, past the limit %d MiB", m>>20, limit>>20)
	}
}
