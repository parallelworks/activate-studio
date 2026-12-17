package memlimit

import (
	"context"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// hog starts a python3 holding mb MiB, through sh; with detach it leaves
// sh for a session of its own and sh exits, as a daemon does. It returns
// the python's process id.
func hog(t *testing.T, mb int, detach bool) int {
	t.Helper()
	// Its id first, so the test can mark it before it grows.
	py := "import os,time; print(os.getpid(), flush=True); time.sleep(0.5); b=b'\\x01'*(" + strconv.Itoa(mb) + "<<20); time.sleep(60)"
	script := "exec python3 -c \"" + py + "\""
	if detach {
		script = "setsid python3 -c \"" + py + "\" & sleep 0.5"
	}
	cmd := exec.Command("sh", "-c", script)
	out, _ := cmd.StdoutPipe()
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	if !detach {
		go cmd.Wait()
	}
	b := make([]byte, 32)
	n, _ := out.Read(b)
	pid, err := strconv.Atoi(strings.TrimSpace(string(b[:n])))
	if err != nil {
		t.Fatalf("hog: %q", b[:n])
	}
	if detach {
		cmd.Wait()
	}
	return pid
}

// gone reports whether process pid has exited: no longer there, or a
// zombie waiting to be waited for.
func gone(pid int) bool {
	b, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	if err != nil {
		return true
	}
	i := strings.LastIndexByte(string(b), ')')
	return i > 0 && strings.HasPrefix(strings.TrimSpace(string(b[i+1:])), "Z")
}

// The Governor adopts a process that left its parent for a session of its
// own, counts it, and stops it over the limit; it stops an indexing
// program before a service, and waits for what it adopted once it exits.
func TestGovernAdoptsAndStops(t *testing.T) {
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("no python3")
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go Govern(ctx, 200<<20, slog.New(slog.NewTextHandler(io.Discard, nil)))
	time.Sleep(200 * time.Millisecond) // the subreaper set
	svc := hog(t, 120, false)
	Mark(svc, Service)
	idx := hog(t, 120, false)
	Mark(idx, Index)
	deadline := time.Now().Add(5 * time.Second)
	for !gone(idx) && time.Now().Before(deadline) {
		time.Sleep(100 * time.Millisecond)
	}
	if !gone(idx) {
		t.Fatal("the indexing program was not stopped")
	}
	if gone(svc) {
		t.Fatal("the service was stopped before the indexing program, or with it")
	}
	syscall.Kill(svc, syscall.SIGKILL)
	time.Sleep(2500 * time.Millisecond) // past the calm after a stop
	orphan := hog(t, 300, true)
	deadline = time.Now().Add(6 * time.Second)
	for !gone(orphan) && time.Now().Before(deadline) {
		time.Sleep(100 * time.Millisecond)
	}
	if !gone(orphan) {
		t.Fatal("a process that left for a session of its own was not counted and stopped")
	}
	// Adopted, it is waited for: no zombie stays behind.
	deadline = time.Now().Add(12 * time.Second)
	for time.Now().Before(deadline) {
		if _, err := os.Stat("/proc/" + strconv.Itoa(orphan)); err != nil {
			return
		}
		time.Sleep(200 * time.Millisecond)
	}
	t.Fatal("the adopted process was left a zombie")
}
