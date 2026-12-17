//go:build linux || darwin || windows

package memlimit

import (
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"
)

// hogEnv makes the test binary a memory hog (TestMain) instead of running
// the tests; spawnEnv makes it start such a hog and exit at once, leaving
// the hog without its parent, as a daemon is.
const (
	hogEnv   = "MEMLIMIT_TEST_HOG_MIB"
	spawnEnv = "MEMLIMIT_TEST_SPAWN"
)

func TestMain(m *testing.M) {
	if os.Getenv(spawnEnv) != "" {
		cmd := exec.Command(os.Args[0])
		cmd.Env = withoutSpawn()
		cmd.Stdout = os.Stdout
		if err := cmd.Start(); err != nil {
			os.Exit(1)
		}
		time.Sleep(300 * time.Millisecond) // the hog printed its id
		os.Exit(0)
	}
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

func withoutSpawn() []string {
	var env []string
	for _, e := range os.Environ() {
		if !strings.HasPrefix(e, spawnEnv+"=") {
			env = append(env, e)
		}
	}
	return env
}

// startHog starts this test binary holding mb MiB, through a parent that
// exits at once when orphan is set, and returns the hog's process id.
func startHog(t *testing.T, mb int, orphan bool) int {
	t.Helper()
	cmd := exec.Command(os.Args[0])
	cmd.Env = append(os.Environ(), hogEnv+"="+strconv.Itoa(mb))
	if orphan {
		cmd.Env = append(cmd.Env, spawnEnv+"=1")
	}
	out, _ := cmd.StdoutPipe()
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	b := make([]byte, 32)
	n, _ := out.Read(b)
	pid, err := strconv.Atoi(strings.TrimSpace(string(b[:n])))
	if err != nil {
		t.Fatalf("hog: %q", b[:n])
	}
	if orphan {
		cmd.Wait()
	} else {
		go cmd.Wait()
	}
	return pid
}

func waitGone(pid int, d time.Duration) bool {
	deadline := time.Now().Add(d)
	for time.Now().Before(deadline) {
		if gone(pid) {
			return true
		}
		time.Sleep(100 * time.Millisecond)
	}
	return gone(pid)
}
