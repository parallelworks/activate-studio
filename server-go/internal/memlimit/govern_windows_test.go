package memlimit

import (
	"context"
	"log/slog"
	"os"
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

func peakJob(t *testing.T) uint64 {
	var info windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION
	if err := windows.QueryInformationJobObject(studioJob, windows.JobObjectExtendedLimitInformation, uintptr(unsafe.Pointer(&info)), uint32(unsafe.Sizeof(info)), nil); err != nil {
		t.Fatal(err)
	}
	return uint64(info.PeakJobMemoryUsed)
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
	svc := startHog(t, 150, false)
	Mark(svc, Service)
	idx := startHog(t, 250, false)
	Mark(idx, Index)
	if !waitGone(idx, 6*time.Second) {
		t.Fatal("the indexing program was not stopped")
	}
	if gone(svc) {
		t.Fatal("the service was stopped before the indexing program, or with it")
	}
	kill(svc)
	time.Sleep(2500 * time.Millisecond)
	orphan := startHog(t, 380, true)
	if !waitGone(orphan, 8*time.Second) {
		kill(orphan)
		t.Fatal("a process whose parent exited was not counted and stopped")
	}
	// One program asking for more than the whole limit at once: the
	// system refuses it, whatever the Governor saw.
	big := startHog(t, 600, false)
	if !waitGone(big, 8*time.Second) {
		kill(big)
		t.Fatal("a program asking past the limit kept running")
	}
	if p := peakJob(t); p > limit {
		t.Fatalf("the job committed %d, past its limit %d", p, limit)
	} else {
		t.Logf("peak job memory %d MiB of %d", p>>20, limit>>20)
	}
}
