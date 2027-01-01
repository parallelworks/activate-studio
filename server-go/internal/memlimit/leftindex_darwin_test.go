package memlimit

import (
	"bufio"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// leftProgram starts sh -c script as an index writer of folder for the
// server id, in a group of its own, and says when it has ended.
func leftProgram(t *testing.T, id, folder, script string) (*exec.Cmd, chan struct{}) {
	t.Helper()
	cmd := exec.Command("sh", "-c", script)
	cmd.Env = append(os.Environ(), ServerEnv+"="+id, IndexWriterEnv+"="+IndexWriterMark(folder))
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	ended := make(chan struct{})
	go func() { cmd.Wait(); close(ended) }()
	t.Cleanup(func() { syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL); <-ended })
	return cmd, ended
}

func endedIn(ended chan struct{}, d time.Duration) bool {
	select {
	case <-ended:
		return true
	case <-time.After(d):
		return false
	}
}

// parentOf is pid's parent, as the process table has it; 0 where it is
// not there.
func parentOf(pid int) int {
	ps, _ := darwinProcs()
	for _, p := range ps {
		if p.pid == pid {
			return p.ppid
		}
	}
	return 0
}

// alivePid is whether pid still runs (and is not a zombie).
func alivePid(pid int) bool {
	_, gone, err := procStartOf(pid)
	if err != nil || gone {
		return false
	}
	ps, _ := darwinProcs()
	for _, p := range ps {
		if p.pid == pid {
			return !p.zombie
		}
	}
	return false
}

// On a Mac, a start ends the index writers of its data folder that a
// server no longer running left, with what runs in their group, and
// leaves those of a running server and of another data folder, as a
// Studio beside it (a Preview beside a Stable) has them.
func TestAStartEndsWhatAKilledStudioOfItsDataFolderLeft(t *testing.T) {
	ownID() // this server's id, as a server has it from its start
	leftTermWait = 200 * time.Millisecond
	here, other := t.TempDir(), t.TempDir()
	// A server that ran and is no longer running: an id with its pid and
	// start, read while it ran.
	gone := exec.Command("sleep", "30")
	if err := gone.Start(); err != nil {
		t.Fatal(err)
	}
	deadID := serverID(gone.Process.Pid)
	gone.Process.Kill()
	gone.Wait()
	// A server running now: another program's id.
	live := exec.Command("sleep", "30")
	if err := live.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { live.Process.Kill(); live.Wait() })
	liveID := serverID(live.Process.Pid)

	// A pass with a helper in its group.
	_, leftEnded := leftProgram(t, deadID, here, "sleep 30 & wait")
	// A pass that ends on TERM, with a helper in its group that does not:
	// once its leader is gone, the helper is ended by KILL on its own.
	stubborn := filepath.Join(t.TempDir(), "helper")
	_, stubbornPass := leftProgram(t, deadID, here, `sh -c "trap '' TERM; echo \$\$ > `+stubborn+`; exec sleep 30" & wait`)
	_, runningEnded := leftProgram(t, liveID, here, "sleep 30")
	_, otherEnded := leftProgram(t, deadID, other, "sleep 30")
	time.Sleep(300 * time.Millisecond) // their environments are readable

	var b []byte
	for deadline := time.Now().Add(5 * time.Second); len(b) == 0 && time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		b, _ = os.ReadFile(stubborn)
	}
	helper, err := strconv.Atoi(strings.TrimSpace(string(b)))
	if err != nil {
		t.Fatalf("the stubborn helper: %q", b)
	}
	t.Cleanup(func() { syscall.Kill(helper, syscall.SIGKILL) })

	if n := EndLeftIndexWriters(slog.New(slog.DiscardHandler), here, false); n < 3 {
		t.Fatalf("ended %d, want the two passes and the stubborn helper", n)
	}
	if !endedIn(leftEnded, 5*time.Second) {
		t.Error("what the killed Studio left still runs")
	}
	if !endedIn(stubbornPass, 5*time.Second) {
		t.Error("the pass that ends on TERM still runs")
	}
	for deadline := time.Now().Add(5 * time.Second); alivePid(helper) && time.Now().Before(deadline); {
		time.Sleep(50 * time.Millisecond)
	}
	if alivePid(helper) {
		t.Error("the helper that ignores TERM outlived its pass")
	}
	if endedIn(runningEnded, 500*time.Millisecond) {
		t.Error("a running Studio's program was ended")
	}
	if endedIn(otherEnded, 100*time.Millisecond) {
		t.Error("another data folder's program was ended")
	}
}

// At its stop, a server ends its own index writers that lost their parent
// (a pass killed before it ended its helpers), and no others of its own.
func TestTheStopEndsItsOwnThatLostTheirParent(t *testing.T) {
	leftTermWait = 200 * time.Millisecond
	here := t.TempDir()
	// The orphan writes nowhere the test reads, so the shell's output
	// ends with the shell.
	cmd := exec.Command("sh", "-c", "sleep 30 >/dev/null 2>&1 & echo $!")
	cmd.Env = append(os.Environ(), ServerEnv+"="+ownID(), IndexWriterEnv+"="+IndexWriterMark(here))
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	out, _ := cmd.StdoutPipe()
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	line, _ := bufio.NewReader(out).ReadString('\n')
	io.Copy(io.Discard, out)
	cmd.Wait()
	t0 := time.Now()
	orphan, err := strconv.Atoi(strings.TrimSpace(line))
	if err != nil {
		t.Fatalf("%q", line)
	}
	t.Cleanup(func() { syscall.Kill(orphan, syscall.SIGKILL) })
	_, childEnded := leftProgram(t, ownID(), here, "sleep 30")
	time.Sleep(300 * time.Millisecond)

	if !alivePid(orphan) {
		t.Fatal("the helper that lost its parent ended before the test looked")
	}
	if p := parentOf(orphan); p != 1 {
		t.Fatalf("the helper's parent is %d, not 1", p)
	}
	if e := environ(orphan); e[ServerEnv] != ownID() || e[IndexWriterEnv] != IndexWriterMark(here) {
		t.Fatalf("the helper's environment, as read: %q %q", e[ServerEnv], e[IndexWriterEnv])
	}
	if n := EndLeftIndexWriters(slog.New(slog.DiscardHandler), here, false); n != 0 {
		t.Fatalf("a start ended %d of this server's own", n)
	}
	if n := EndLeftIndexWriters(slog.New(slog.DiscardHandler), here, true); n != 1 {
		t.Fatalf("the stop ended %d", n)
	}
	for deadline := time.Now().Add(5 * time.Second); alivePid(orphan) && time.Now().Before(deadline); {
		time.Sleep(50 * time.Millisecond)
	}
	if alivePid(orphan) {
		t.Error("the helper that lost its parent still runs")
	}
	if d := time.Since(t0); d > 20*time.Second {
		t.Errorf("it took %v: the helper ended by itself", d)
	}
	if endedIn(childEnded, 300*time.Millisecond) {
		t.Error("a program with its parent was ended")
	}
}
