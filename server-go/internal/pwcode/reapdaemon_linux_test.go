//go:build linux

package pwcode

import (
	"context"
	"errors"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/parallelworks/activate-studio/server-go/internal/platform"
)

// A daemon killed by its pid is a zombie child of the Studio, the
// subreaper of what it starts, until the Studio waits for it: pw counts
// that pid alive, and a session the daemon held stays "open in another
// piko". Once its socket is dead, the Studio waits for it at once. A
// zombie child the Studio never saw answer as a daemon is left as it was,
// for whatever started it (memlimit waits for it later).
//
// It runs in a process of its own, made the subreaper there.
func TestAKilledDaemonIsWaitedForAtOnce(t *testing.T) {
	switch os.Getenv("PWCODE_REAP_TEST") {
	case "daemon":
		serveStandDaemon(os.Getenv("PWCODE_REAP_SOCK"))
		return
	case "studio":
		killedDaemonStudio(t)
		return
	}
	cmd := exec.Command(os.Args[0], "-test.run", "^TestAKilledDaemonIsWaitedForAtOnce$", "-test.v")
	cmd.Env = append(os.Environ(), "PWCODE_REAP_TEST=studio")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if strings.Contains(string(out), "--- SKIP") {
		t.Skipf("%s", out)
	}
}

// serveStandDaemon answers each request on sock with its status, its pid
// its own, until it is killed.
func serveStandDaemon(sock string) {
	l, err := net.Listen("unix", sock)
	if err != nil {
		os.Exit(2)
	}
	http.Serve(l, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		send(w, 200, map[string]any{"protocolVersion": 2, "version": "v", "pid": os.Getpid()})
	}))
	os.Exit(2)
}

// detached starts sh -c script with env, which starts a process and
// leaves it, and gives the pid the script prints: the process becomes a
// child of this one, the subreaper.
func detached(t *testing.T, script string, env ...string) int {
	t.Helper()
	cmd := exec.Command("sh", "-c", script, os.Args[0])
	cmd.Env = append(os.Environ(), env...)
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(out)))
	if err != nil {
		t.Fatal(err)
	}
	return pid
}

// zombieChild reports whether pid is a zombie whose parent is this process.
func zombieChild(pid int) bool {
	b, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	if err != nil {
		return false
	}
	s := string(b)
	i := strings.LastIndex(s, ") ")
	f := strings.Fields(s[i+2:])
	return len(f) > 1 && f[0] == "Z" && f[1] == strconv.Itoa(os.Getpid())
}

// killedToZombie kills pid and waits until it is a zombie child of this
// process.
func killedToZombie(t *testing.T, pid int) {
	t.Helper()
	if err := syscall.Kill(pid, syscall.SIGKILL); err != nil {
		t.Fatal(err)
	}
	for until := time.Now().Add(5 * time.Second); !zombieChild(pid); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(until) {
			t.Fatalf("pid %d did not become a zombie child of the test", pid)
		}
	}
}

func killedDaemonStudio(t *testing.T) {
	if err := unix.Prctl(unix.PR_SET_CHILD_SUBREAPER, 1, 0, 0, 0); err != nil {
		t.Skip("cannot be a subreaper here:", err)
	}
	dir, err := os.MkdirTemp("", "pwr")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	sock := filepath.Join(dir, "code.sock")
	env := map[string]string{"PW_CODE_SOCKET": sock, "XDG_STATE_HOME": dir, "PATH": "/usr/bin:/bin", "HOME": dir}
	s := New(platform.New(platform.Options{IndexBase: dir, Home: dir,
		LookupEnv: func(k string) (string, bool) { v, ok := env[k]; return v, ok }}))
	ctx := context.Background()

	// Another zombie child of the Studio, one that never answered as a
	// daemon: its owner's to wait for.
	other := detached(t, `sleep 30 >/dev/null 2>&1 & echo $!`)
	killedToZombie(t, other)
	t.Cleanup(func() {
		var ws syscall.WaitStatus
		syscall.Wait4(other, &ws, 0, nil)
	})

	pid := detached(t, `"$0" -test.run '^TestAKilledDaemonIsWaitedForAtOnce$' >/dev/null 2>&1 & echo $!`,
		"PWCODE_REAP_TEST=daemon", "PWCODE_REAP_SOCK="+sock)
	t.Cleanup(func() {
		syscall.Kill(pid, syscall.SIGKILL)
		var ws syscall.WaitStatus
		syscall.Wait4(pid, &ws, 0, nil)
	})
	for until := time.Now().Add(10 * time.Second); ; time.Sleep(50 * time.Millisecond) {
		if st := s.Status(ctx, s.account); st != nil {
			if got := pidOf(st); got != pid {
				t.Fatalf("the daemon says it is pid %d, started as %d", got, pid)
			}
			break
		}
		if time.Now().After(until) {
			t.Fatal("the daemon did not answer")
		}
	}

	killedToZombie(t, pid)
	// A message sent a moment later: the daemon does not answer, and its
	// pid is no longer there for pw to count alive.
	if st := s.Status(ctx, s.account); st != nil {
		t.Fatalf("a killed daemon answered: %v", st)
	}
	for until := time.Now().Add(2 * time.Second); processAlive(pid); time.Sleep(20 * time.Millisecond) {
		if time.Now().After(until) {
			t.Fatalf("the killed daemon (pid %d) is still a zombie of the Studio, which pw counts alive", pid)
		}
	}
	if err := syscall.Kill(pid, 0); !errors.Is(err, syscall.ESRCH) {
		t.Fatalf("pid %d: %v", pid, err)
	}
	if !zombieChild(other) {
		t.Fatalf("a zombie child that never answered as a daemon (pid %d) was waited for", other)
	}
}
