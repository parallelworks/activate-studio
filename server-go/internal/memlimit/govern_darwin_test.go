package memlimit

import (
	"context"
	"io"
	"log/slog"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// gone reports whether process pid has exited: no longer there, or a
// zombie waiting to be waited for.
func gone(pid int) bool {
	p, err := unix.SysctlKinfoProc("kern.proc.pid", pid)
	return err != nil || p.Proc.P_pid != int32(pid) || p.Proc.P_stat == zombieState
}

// The Governor counts the processes the server starts by their memory
// footprint, stops an indexing program before a service, and follows a
// process whose parent exited (launchd took it over) and stops it too.
func TestGovernFollowsAndStops(t *testing.T) {
	if m, ok := footprint(syscall.Getpid()); !ok || m == 0 {
		t.Fatalf("own footprint: %d %v", m, ok)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go Govern(ctx, 200<<20, slog.New(slog.NewTextHandler(io.Discard, nil)))
	svc := startHog(t, 120, false)
	Mark(svc, Service)
	idx := startHog(t, 120, false)
	Mark(idx, Index)
	if !waitGone(idx, 5*time.Second) {
		t.Fatal("the indexing program was not stopped")
	}
	if gone(svc) {
		t.Fatal("the service was stopped before the indexing program, or with it")
	}
	syscall.Kill(svc, syscall.SIGKILL)
	time.Sleep(2500 * time.Millisecond) // past the calm after a stop
	orphan := startHog(t, 300, true)
	if p, _ := unix.SysctlKinfoProc("kern.proc.pid", orphan); p != nil && p.Eproc.Ppid != 1 {
		t.Logf("orphan's parent: %d", p.Eproc.Ppid)
	}
	if !waitGone(orphan, 6*time.Second) {
		syscall.Kill(orphan, syscall.SIGKILL)
		t.Fatal("a process whose parent exited was not followed and stopped")
	}
}

func TestCmdlineDarwin(t *testing.T) {
	args := cmdline(syscall.Getpid())
	if len(args) == 0 {
		t.Fatal("no arguments read")
	}
}
