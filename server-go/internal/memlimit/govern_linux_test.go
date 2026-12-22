package memlimit

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

// hogEnv makes the test binary a memory hog (TestMain) instead of running
// the tests.
const hogEnv = "MEMLIMIT_TEST_HOG_MIB"

func TestMain(m *testing.M) {
	if v := os.Getenv(hogEnv); v != "" {
		mb, _ := strconv.Atoi(v)
		// Its id first, so the test can mark it before it grows.
		fmt.Println(os.Getpid())
		time.Sleep(500 * time.Millisecond)
		b := make([]byte, mb<<20)
		for i := range b {
			b[i] = 1
		}
		time.Sleep(time.Minute)
		runtime.KeepAlive(b)
		os.Exit(0)
	}
	os.Exit(m.Run())
}

// hog starts this test binary holding mb MiB; with detach it starts it
// through sh, leaving for a session of its own while sh exits, as a
// daemon does. It returns the hog's process id.
func hog(t *testing.T, mb int, detach bool) int {
	t.Helper()
	cmd := exec.Command(os.Args[0])
	if detach {
		cmd = exec.Command("sh", "-c", `setsid "$0" & sleep 2`, os.Args[0])
	}
	cmd.Env = append(os.Environ(), hogEnv+"="+strconv.Itoa(mb))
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
	t.Setenv(Env, "200M")
	t.Setenv(LockEnv, "")
	st.once = sync.Once{}
	Init("")
	// The governor has stopped when the test ends: the next test resets the
	// limit it reads.
	ctx, cancel := context.WithCancel(context.Background())
	stopped := make(chan struct{})
	go func() { defer close(stopped); Govern(ctx, slog.New(slog.NewTextHandler(io.Discard, nil))) }()
	defer func() { cancel(); <-stopped }()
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
