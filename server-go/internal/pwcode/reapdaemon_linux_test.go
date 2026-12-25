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
	"runtime"
	"runtime/debug"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/unix"

	"github.com/parallelworks/activate-studio/server-go/internal/platform"
)

// The process state a killed daemon passes through, held: the daemon's
// socket is dead and its pid shows Z (its main thread has ended), while
// another thread of it runs on for 300 ms, so it cannot be waited for
// yet. The Studio's first try at the dead socket waits for it.
func TestADaemonThatEndsSlowlyIsWaitedFor(t *testing.T) {
	if inSubreaper(t, slowEndStudio) {
		return
	}
}

// init serves as a daemon whose main thread ends alone, when this test
// binary is started as one (PWCODE_REAP_TEST=leader): package init runs on
// the main thread, whose id is the process's pid.
func init() {
	if os.Getenv("PWCODE_REAP_TEST") != "leader" {
		return
	}
	debug.SetGCPercent(-1)
	end := make(chan struct{})
	sock := os.Getenv("PWCODE_REAP_SOCK")
	os.Remove(sock)
	l, err := net.Listen("unix", sock)
	if err != nil {
		os.Exit(2)
	}
	go http.Serve(l, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/end-slowly" {
			send(w, 200, map[string]any{"protocolVersion": 2, "version": "v", "pid": os.Getpid()})
			return
		}
		send(w, 200, map[string]any{})
		go func() {
			// From here on only raw system calls: the main thread, gone,
			// takes the scheduler's state with it.
			runtime.LockOSThread()
			l.Close()
			close(end)
			ts := unix.Timespec{Nsec: 300 * 1e6}
			syscall.RawSyscall(syscall.SYS_NANOSLEEP, uintptr(unsafe.Pointer(&ts)), 0, 0)
			syscall.RawSyscall(syscall.SYS_EXIT_GROUP, 0, 0, 0)
		}()
	}))
	<-end
	syscall.RawSyscall(syscall.SYS_EXIT, 0, 0, 0)
}

// A daemon killed by its pid is a zombie child of the Studio, the
// subreaper of what it starts, until the Studio waits for it: pw counts
// that pid alive, and a session the daemon held stays "open in another
// piko". Once its socket is dead, the Studio waits for it at once. A
// zombie child the Studio never saw answer as a daemon is left as it was,
// for whatever started it (memlimit waits for it later).
//
// The daemon has many busy threads, as pw's has: killed, its socket is
// dead and its pid shows Z while some of them still run, and it cannot be
// waited for until they are gone.
//
// Each test runs in a process of its own, made the subreaper there.
func TestAKilledDaemonIsWaitedForAtOnce(t *testing.T) {
	if inSubreaper(t, killedDaemonStudio) {
		return
	}
}

// A killed daemon not taken when its socket died (here the try is made to
// miss) is taken at the next status, which the next daemon answers; the
// next daemon, live, is left as it is.
func TestADaemonMissedOnceIsTakenAtTheNextStatus(t *testing.T) {
	if inSubreaper(t, missedDaemonStudio) {
		return
	}
}

// inSubreaper runs the test that calls it in a process of its own, where
// studio runs; in a process started as a daemon (detached), it serves as
// one. It reports whether this process was one of those.
func inSubreaper(t *testing.T, studio func(t *testing.T)) bool {
	switch os.Getenv("PWCODE_REAP_TEST") {
	case "daemon":
		serveStandDaemon(os.Getenv("PWCODE_REAP_SOCK"))
		return true
	case "busy":
		d, err := time.ParseDuration(os.Getenv("PWCODE_REAP_BUSY"))
		if err != nil || d > 30*time.Second {
			d = 30 * time.Second
		}
		for end := time.Now().Add(d); time.Now().Before(end); {
		}
		os.Exit(0)
	case "studio":
		if err := unix.Prctl(unix.PR_SET_CHILD_SUBREAPER, 1, 0, 0, 0); err != nil {
			t.Skip("cannot be a subreaper here:", err)
		}
		studio(t)
		return true
	}
	cmd := exec.Command(os.Args[0], "-test.run", "^"+t.Name()+"$", "-test.v")
	cmd.Env = append(os.Environ(), "PWCODE_REAP_TEST=studio")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if strings.Contains(string(out), "--- SKIP") {
		t.Skipf("%s", out)
	}
	return false
}

// serveStandDaemon answers each request on sock with its status, its pid
// its own, until it is killed, with 60 busy threads beside.
func serveStandDaemon(sock string) {
	for range 60 {
		go func() {
			runtime.LockOSThread()
			b := make([]byte, 1<<16)
			for {
				for j := range b {
					b[j]++
				}
				time.Sleep(time.Millisecond)
			}
		}()
	}
	os.Remove(sock)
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

// reapBed is a Studio whose account daemon answers on sock, with a zombie
// child beside that never answered as a daemon.
type reapBed struct {
	s     *Service
	sock  string
	other int
}

func newReapBed(t *testing.T) *reapBed {
	dir, err := os.MkdirTemp("", "pwr")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	b := &reapBed{sock: filepath.Join(dir, "code.sock")}
	env := map[string]string{"PW_CODE_SOCKET": b.sock, "XDG_STATE_HOME": dir, "PATH": "/usr/bin:/bin", "HOME": dir}
	b.s = New(platform.New(platform.Options{IndexBase: dir, Home: dir,
		LookupEnv: func(k string) (string, bool) { v, ok := env[k]; return v, ok }}))
	// Its owner's to wait for.
	b.other = detached(t, `sleep 30 >/dev/null 2>&1 & echo $!`)
	killedToZombie(t, b.other)
	t.Cleanup(func() {
		var ws syscall.WaitStatus
		syscall.Wait4(b.other, &ws, 0, nil)
	})
	return b
}

// daemon starts a daemon on the bed's socket and waits until its status
// answers: its pid.
func (b *reapBed) daemon(t *testing.T) int {
	t.Helper()
	pid := detached(t, `"$0" -test.run '^`+t.Name()+`$' >/dev/null 2>&1 & echo $!`,
		"PWCODE_REAP_TEST=daemon", "PWCODE_REAP_SOCK="+b.sock)
	t.Cleanup(func() {
		syscall.Kill(pid, syscall.SIGKILL)
		var ws syscall.WaitStatus
		syscall.Wait4(pid, &ws, 0, nil)
	})
	for until := time.Now().Add(10 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		if st := b.s.Status(context.Background(), b.s.account); st != nil && pidOf(st) == pid {
			return pid
		}
		if time.Now().After(until) {
			t.Fatalf("the daemon (pid %d) did not answer", pid)
		}
	}
}

// killUntilDead kills pid and asks for the status until it does not
// answer: the first status after its socket died.
func (b *reapBed) killUntilDead(t *testing.T, pid int) {
	t.Helper()
	if err := syscall.Kill(pid, syscall.SIGKILL); err != nil {
		t.Fatal(err)
	}
	for until := time.Now().Add(5 * time.Second); b.s.Status(context.Background(), b.s.account) != nil; {
		if time.Now().After(until) {
			t.Fatal("a killed daemon still answers")
		}
	}
}

// behind makes every thread of pid the last to run (nice 19).
func behind(t *testing.T, pid int) {
	t.Helper()
	tasks, err := os.ReadDir("/proc/" + strconv.Itoa(pid) + "/task")
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range tasks {
		if tid, err := strconv.Atoi(e.Name()); err == nil {
			unix.Setpriority(unix.PRIO_PROCESS, tid, 19)
		}
	}
}

// busy starts n processes that keep a processor busy for d, each stopped
// by its pid at the end of the test where it has not ended. Each is this
// test binary itself, so stopping it leaves nothing running.
func busy(t *testing.T, n int, d time.Duration) {
	t.Helper()
	var cmds []*exec.Cmd
	for range n {
		c := exec.Command(os.Args[0], "-test.run", "^"+t.Name()+"$")
		c.Env = append(os.Environ(), "PWCODE_REAP_TEST=busy", "PWCODE_REAP_BUSY="+d.String())
		c.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGKILL}
		if err := c.Start(); err != nil {
			t.Fatal(err)
		}
		cmds = append(cmds, c)
	}
	t.Cleanup(func() {
		for _, c := range cmds {
			c.Process.Kill()
			c.Wait()
		}
	})
}

func (b *reapBed) otherLeft(t *testing.T) {
	t.Helper()
	if !zombieChild(b.other) {
		t.Fatalf("a zombie child that never answered as a daemon (pid %d) was waited for", b.other)
	}
}

func gonePid(t *testing.T, pid int, when string) {
	t.Helper()
	if err := syscall.Kill(pid, 0); !errors.Is(err, syscall.ESRCH) {
		t.Fatalf("the ended daemon (pid %d) is still there %s (%v): pw counts it alive", pid, when, err)
	}
}

func killedDaemonStudio(t *testing.T) {
	b := newReapBed(t)
	pid := b.daemon(t)
	// A busy computer: its threads, behind other work, end slowly once
	// killed, as on a loaded runner.
	behind(t, pid)
	busy(t, 4, 300*time.Millisecond)
	b.killUntilDead(t, pid)
	gonePid(t, pid, "after the status that found its socket dead")
	b.otherLeft(t)
}

func slowEndStudio(t *testing.T) {
	b := newReapBed(t)
	pid := detached(t, `"$0" -test.run '^$' >/dev/null 2>&1 & echo $!`,
		"PWCODE_REAP_TEST=leader", "PWCODE_REAP_SOCK="+b.sock)
	t.Cleanup(func() {
		syscall.Kill(pid, syscall.SIGKILL)
		var ws syscall.WaitStatus
		syscall.Wait4(pid, &ws, 0, nil)
	})
	ctx := context.Background()
	for until := time.Now().Add(10 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		if st := b.s.Status(ctx, b.s.account); st != nil && pidOf(st) == pid {
			break
		}
		if time.Now().After(until) {
			t.Fatalf("the daemon (pid %d) did not answer", pid)
		}
	}
	if _, err := b.s.account.Call(ctx, http.MethodGet, "/end-slowly", nil, 5*time.Second); err != nil {
		t.Fatal(err)
	}
	for until := time.Now().Add(5 * time.Second); !zombieChild(pid); {
		if time.Now().After(until) {
			t.Fatalf("pid %d did not show Z", pid)
		}
	}
	if st := b.s.Status(ctx, b.s.account); st != nil {
		t.Fatalf("a daemon whose socket was closed answered: %v", st)
	}
	gonePid(t, pid, "after the status that found its socket dead")
	b.otherLeft(t)
}

func missedDaemonStudio(t *testing.T) {
	b := newReapBed(t)
	// Every try misses until the next daemon answers.
	var missing atomic.Bool
	var tries atomic.Int32
	b.s.reapOf = func(pid int, start int64) bool {
		if missing.Load() {
			tries.Add(1)
			return false
		}
		return waitIfOurZombie(pid, start)
	}
	first := b.daemon(t)
	missing.Store(true)
	b.killUntilDead(t, first)
	if tries.Load() == 0 {
		t.Fatal("no try was made when the socket died")
	}
	next := b.daemon(t)
	if err := syscall.Kill(first, 0); err != nil {
		t.Fatalf("the tries made to miss took pid %d anyway: %v", first, err)
	}
	missing.Store(false)
	if st := b.s.Status(context.Background(), b.s.account); st == nil || pidOf(st) != next {
		t.Fatalf("the next daemon (pid %d) did not answer: %v", next, st)
	}
	gonePid(t, first, "after the next daemon's status")
	if err := syscall.Kill(next, 0); err != nil || zombieChild(next) {
		t.Fatalf("the next daemon (pid %d), live, was touched: %v", next, err)
	}
	b.otherLeft(t)
}
