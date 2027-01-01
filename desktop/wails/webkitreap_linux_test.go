//go:build linux

package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

func TestReadStatTakesCommToTheLastParen(t *testing.T) {
	f := filepath.Join(t.TempDir(), "stat")
	os.WriteFile(f, []byte("4242 (WebKit (Web) Process) S 17 4242 4242 0 -1\n"), 0o644)
	pid, comm, state, ppid, ok := readStat(f)
	if !ok || pid != 4242 || comm != "WebKit (Web) Process" || state != "S" || ppid != 17 {
		t.Fatalf("%d %q %q %d %v", pid, comm, state, ppid, ok)
	}
}

// A child named WebKit... that does not end by itself is stopped within the
// bound; other children are left alone.
func TestReapWebKitStopsLeftoverHelpers(t *testing.T) {
	dir := t.TempDir()
	helper := filepath.Join(dir, "WebKitWebProcess")
	if err := os.Symlink("/bin/sleep", helper); err != nil {
		t.Skip(err)
	}
	wk := exec.Command(helper, "30")
	other := exec.Command("/bin/sleep", "30")
	if err := wk.Start(); err != nil {
		t.Fatal(err)
	}
	if err := other.Start(); err != nil {
		t.Fatal(err)
	}
	defer other.Process.Kill()
	go wk.Wait()
	time.Sleep(100 * time.Millisecond)
	if n := webKitChildren(os.Getpid()); len(n) != 1 || n[0] != wk.Process.Pid {
		t.Fatalf("children named WebKit: %v", n)
	}
	start := time.Now()
	reapWebKit(300 * time.Millisecond)
	if el := time.Since(start); el > 3*time.Second {
		t.Fatalf("took %v", el)
	}
	if n := webKitChildren(os.Getpid()); len(n) != 0 {
		t.Fatalf("left: %v", n)
	}
	if err := syscall.Kill(other.Process.Pid, 0); err != nil {
		t.Fatal("another child was stopped:", err)
	}
}

// TestHelperNetworkProcess stands in for WebKit's network process: it
// holds its connection to the shell (fd 3) and ends once that closes, as
// WebKit's does after its last writes.
func TestHelperNetworkProcess(t *testing.T) {
	if os.Getenv("STUDIO_TEST_NETWORK_PROCESS") != "1" {
		t.Skip("run by TestEndWebKit")
	}
	b := make([]byte, 1)
	_, _ = os.NewFile(3, "connection").Read(b)
	os.Exit(0)
}

// Once the window is gone, the page's own process is sent TERM at once.
// The network process is not: its connection to the shell is closed, and
// it ends on its own, which keeps its last writes of the page's storage.
// One with no connection to close is sent TERM after networkWait. Other
// children are left alone.
func TestEndWebKit(t *testing.T) {
	dir := t.TempDir()
	link := func(name, to string) string {
		p := filepath.Join(dir, name)
		if err := os.Symlink(to, p); err != nil {
			t.Skip(err)
		}
		return p
	}
	page := exec.Command(link("WebKitWebProcess", "/bin/sleep"), "30")
	if err := page.Start(); err != nil {
		t.Fatal(err)
	}
	go page.Wait()
	defer page.Process.Kill()
	fds, err := unix.Socketpair(unix.AF_UNIX, unix.SOCK_STREAM|unix.SOCK_CLOEXEC, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer unix.Close(fds[0])
	net := exec.Command(link("WebKitNetworkProcess", os.Args[0]), "-test.run=^TestHelperNetworkProcess$")
	net.Env = append(os.Environ(), "STUDIO_TEST_NETWORK_PROCESS=1")
	theirs := os.NewFile(uintptr(fds[1]), "theirs")
	net.ExtraFiles = []*os.File{theirs}
	if err := net.Start(); err != nil {
		t.Fatal(err)
	}
	theirs.Close()
	netEnded := make(chan error, 1)
	go func() { netEnded <- net.Wait() }()
	defer net.Process.Kill()
	other := exec.Command("/bin/sleep", "30")
	if err := other.Start(); err != nil {
		t.Fatal(err)
	}
	defer other.Process.Kill()
	time.Sleep(200 * time.Millisecond)

	says := endWebKit()
	select {
	case err := <-netEnded:
		if err != nil {
			t.Errorf("the network process did not end on its own: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the network process still runs")
	}
	if !strings.Contains(says, "finished its writes and ended") {
		t.Errorf("endWebKit says %q", says)
	}
	if procLive(page.Process.Pid) {
		t.Error("the page's process still runs")
	}
	if err := syscall.Kill(other.Process.Pid, 0); err != nil {
		t.Fatal("another child was stopped:", err)
	}

	// A network process with no connection to close: TERM after the wait.
	was := networkWait
	networkWait = 300 * time.Millisecond
	defer func() { networkWait = was }()
	stubborn := exec.Command(filepath.Join(dir, "WebKitNetworkProcess"), "-test.run=^TestHelperNetworkProcess$")
	stubborn.Env = net.Env
	r, w, _ := os.Pipe()
	stubborn.ExtraFiles = []*os.File{r}
	if err := stubborn.Start(); err != nil {
		t.Fatal(err)
	}
	r.Close()
	defer w.Close()
	go stubborn.Wait()
	defer stubborn.Process.Kill()
	time.Sleep(200 * time.Millisecond)
	start := time.Now()
	says = endWebKit()
	if !strings.Contains(says, "was not found") || !strings.Contains(says, "TERM") {
		t.Errorf("endWebKit says %q", says)
	}
	if el := time.Since(start); el < networkWait {
		t.Errorf("TERM after %v, within networkWait", el)
	}
	if procLive(stubborn.Process.Pid) {
		t.Error("the network process with no connection still runs")
	}
}
