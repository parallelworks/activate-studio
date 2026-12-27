package main

// A window started from a terminal owns that terminal (#1099). These tests
// run a stand-in for it: this test binary again, as the leader of a session
// whose controlling terminal is a pseudo-terminal the test opened.

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

const terminalOwner = "STUDIO_TEST_TERMINAL_OWNER"

// What the server starts may take the terminal. An interactive shell stops
// the process group it is in with SIGTTIN when that group is not the
// terminal's foreground, and so does a read from the terminal.
func TestServerGroupIsNotStoppedByTheWindowsTerminal(t *testing.T) {
	if os.Getenv(terminalOwner) != "1" {
		inTerminal(t)
		return
	}
	ownsTerminal(t)
	for _, c := range []struct{ what, script string }{
		{"an interactive shell", "bash --norc --noprofile -ic true </dev/null >/dev/null 2>&1; exit 7"},
		{"a read from /dev/tty", "read -r _ </dev/tty; exit 7"},
	} {
		cmd := exec.Command("/bin/bash", "-c", c.script)
		p, err := startServerProcess(cmd, "")
		if err != nil {
			t.Fatal(err)
		}
		go func() { _ = cmd.Wait(); p.exited() }()
		select {
		case <-p.done:
			if code := cmd.ProcessState.ExitCode(); code != 7 {
				t.Errorf("%s: exit status %d, want 7", c.what, code)
			}
		case <-time.After(10 * time.Second):
			t.Errorf("%s stopped the server's process group:\n%s", c.what, groupState(p.pgid))
			p.killTree()
			<-p.done
		}
	}
}

// studio-run.sh reads the login shell's PATH with an interactive login shell
// (login_env). Run in a process group that is not its terminal's foreground,
// as the window ran it, or as a job put in the background, that shell must
// not stop the script, and the server must still get the PATH it sets.
func TestRunScriptIsNotStoppedByItsTerminal(t *testing.T) {
	if _, err := exec.LookPath("setsid"); err != nil {
		t.Skip("without setsid the login probe does not detach (docs/LINUX-APP.md, Use)")
	}
	if os.Getenv(terminalOwner) != "1" {
		inTerminal(t)
		return
	}
	ownsTerminal(t)
	cmd, data := loginProbeCommand(t, "")
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("studio-run.sh: %v", err)
		}
	case <-time.After(20 * time.Second):
		state := groupState(cmd.Process.Pid)
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		<-done
		t.Fatalf("studio-run.sh did not finish; its process group:\n%s", state)
	}
	b, err := os.ReadFile(filepath.Join(data, "started"))
	if err != nil {
		t.Fatal("the server was not started:", err)
	}
	got := strings.Split(string(b), "\n")
	if len(got) < 2 || !strings.Contains(got[0], filepath.Join(cmd.Dir, "from-profile")) || got[1] != "FILE:"+filepath.Join(cmd.Dir, "krb5cc") {
		t.Errorf("the server got PATH and KRB5CCNAME %q, want the login shell's", got)
	}
}

func TestLoginProbeDoesNotOutliveServerStartup(t *testing.T) {
	if _, err := exec.LookPath("setsid"); err != nil {
		t.Skip("login probe does not detach without setsid")
	}
	for _, mode := range []string{"stop", "kill", "finish"} {
		t.Run(mode, func(t *testing.T) {
			startup := `sleep 120 &` + "\n" + `printf '%s %s\n' "$BASHPID" "$!" >"$HOME/probe-pids"` + "\n"
			if mode != "finish" {
				startup += "wait\n"
			}
			cmd, _ := loginProbeCommand(t, startup)
			p, err := startServerProcess(cmd, "")
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(p.killTree)
			go func() { _ = cmd.Wait(); p.exited() }()

			var shell, helper int
			for deadline := time.Now().Add(3 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
				b, _ := os.ReadFile(filepath.Join(cmd.Dir, "probe-pids"))
				if n, _ := fmt.Sscan(string(b), &shell, &helper); n == 2 {
					break
				}
			}
			if shell <= 1 || helper <= 1 {
				t.Fatal("login shell did not report its startup helper")
			}
			defer syscall.Kill(shell, syscall.SIGKILL)
			defer syscall.Kill(helper, syscall.SIGKILL)
			if mode != "finish" && (!processRunning(shell) || !processRunning(helper)) {
				t.Fatal("login shell and its helper must both be running at shutdown")
			}
			deadline := time.Now().Add(2 * time.Second)
			switch mode {
			case "stop":
				was := stopNoStage
				stopNoStage = time.Second
				p.stop()
				stopNoStage = was
			case "kill":
				p.killTree()
			}
			for time.Now().Before(deadline) {
				if !processRunning(shell) && !processRunning(helper) {
					return
				}
				time.Sleep(10 * time.Millisecond)
			}
			t.Errorf("login probe or helper survived %s: shell=%t helper=%t", mode, processRunning(shell), processRunning(helper))
		})
	}
}

// Without procfs (or with /proc/self/stat unreadable) the owner check is off:
// the failed read does not break the loop, the login shell's PATH still comes
// through, the probe keeps to its five-second limit, and nothing is logged.
// The read is stubbed by pointing the script at a stat file that is not there.
func TestLoginProbeWithoutProcfs(t *testing.T) {
	if _, err := exec.LookPath("setsid"); err != nil {
		t.Skip("the probe runs in its own session only with setsid")
	}
	src, err := os.ReadFile(filepath.Join("..", "..", "deploy", "linux", "studio-run.sh"))
	if err != nil {
		t.Fatal(err)
	}
	text := string(src)
	const read = "</proc/self/stat"
	if n := strings.Count(text, read); n != 1 {
		t.Fatalf("studio-run.sh reads /proc/self/stat %d times, want 1", n)
	}
	stub := filepath.Join(t.TempDir(), "stat")
	stubbed := strings.Replace(text, read, "<"+stub, 1)

	t.Run("finish", func(t *testing.T) {
		cmd, data := loginProbeTree(t, stubbed, "")
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		if err := cmd.Run(); err != nil {
			t.Fatalf("studio-run.sh: %v\n%s", err, stderr.String())
		}
		if s := stderr.String(); s != "" {
			t.Errorf("studio-run.sh wrote to stderr without procfs:\n%s", s)
		}
		b, err := os.ReadFile(filepath.Join(data, "started"))
		if err != nil {
			t.Fatal("the server was not started:", err)
		}
		got := strings.Split(string(b), "\n")
		if len(got) < 2 || !strings.Contains(got[0], filepath.Join(cmd.Dir, "from-profile")) || got[1] != "FILE:"+filepath.Join(cmd.Dir, "krb5cc") {
			t.Errorf("the server got PATH and KRB5CCNAME %q, want the login shell's", got)
		}
	})

	t.Run("limit", func(t *testing.T) {
		// The login shell stays up past the limit and records its own and a
		// helper's PID, to show the watchdog's group kill still reaches them.
		startup := "sleep 30 & printf '%s %s\\n' \"$BASHPID\" \"$!\" >\"$HOME/probe-pids\"\nsleep 30\n"
		cmd, data := loginProbeTree(t, stubbed, startup)
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		start := time.Now()
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		done := make(chan error, 1)
		go func() { done <- cmd.Wait() }()
		select {
		case err := <-done:
			if err != nil {
				t.Fatalf("studio-run.sh: %v\n%s", err, stderr.String())
			}
		case <-time.After(30 * time.Second):
			_ = cmd.Process.Kill()
			<-done
			t.Fatal("studio-run.sh did not finish without procfs")
		}
		if took := time.Since(start); took < 4*time.Second {
			t.Errorf("studio-run.sh finished in %s; without procfs the probe should keep to its 5 s limit", took)
		}
		if s := stderr.String(); s != "" {
			t.Errorf("studio-run.sh wrote to stderr without procfs:\n%s", s)
		}
		if _, err := os.Stat(filepath.Join(data, "started")); err != nil {
			t.Fatal("the server was not started:", err)
		}
		var shell, helper int
		b, _ := os.ReadFile(filepath.Join(cmd.Dir, "probe-pids"))
		if n, _ := fmt.Sscan(string(b), &shell, &helper); n != 2 {
			t.Fatalf("login shell did not report its PID and helper: %q", b)
		}
		if processRunning(shell) || processRunning(helper) {
			t.Errorf("login probe or helper survived the limit: shell=%t helper=%t", processRunning(shell), processRunning(helper))
		}
	})
}

// The no-setsid fallback runs the probe's watchdog as a background job under
// job control; the tests that run that fallback skip without setsid, so check
// here that Linux puts such a job in a process group of its own.
func TestJobControlMakesABackgroundGroup(t *testing.T) {
	out, err := exec.Command("/bin/bash", "-c",
		`set -m; sleep 5 & p=$!; echo "$p $(awk '{print $5}' "/proc/$p/stat")"; kill "$p"`).Output()
	if err != nil {
		t.Fatal(err)
	}
	f := strings.Fields(string(out))
	if len(f) != 2 || f[0] != f[1] {
		t.Fatalf("job control did not give the background job its own group: %q", out)
	}
}

func processRunning(pid int) bool {
	b, err := os.ReadFile(filepath.Join("/proc", strconv.Itoa(pid), "stat"))
	if err != nil {
		return false
	}
	s := string(b)
	fields := strings.Fields(s[strings.LastIndexByte(s, ')')+1:])
	return len(fields) > 0 && fields[0] != "Z"
}

func loginProbeCommand(t *testing.T, startup string) (*exec.Cmd, string) {
	t.Helper()
	src, err := os.ReadFile(filepath.Join("..", "..", "deploy", "linux", "studio-run.sh"))
	if err != nil {
		t.Fatal(err)
	}
	return loginProbeTree(t, string(src), startup)
}

// loginProbeTree writes the run script, src, into a stand-in payload and
// returns the command that runs it once against a fresh data folder.
func loginProbeTree(t *testing.T, src, startup string) (*exec.Cmd, string) {
	t.Helper()
	tree, data, home := t.TempDir(), t.TempDir(), t.TempDir()
	write := func(f, body string) {
		touch(t, f, 0o755)
		if err := os.WriteFile(f, []byte(body), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(tree, "studio-run.sh"), src)
	write(filepath.Join(tree, "app", "bin", "studio-server"), "#!/bin/bash\nprintf '%s\\n' \"$PATH\" \"${KRB5CCNAME:-}\" >\"$STUDIO_DATA_DIR/started\"\n")
	write(filepath.Join(home, ".profile"), "PATH=\"$HOME/from-profile:$PATH\"\nexport KRB5CCNAME=FILE:$HOME/krb5cc\n"+startup)

	cmd := exec.Command("/bin/bash", filepath.Join(tree, "studio-run.sh"), "--once", data)
	cmd.Dir = home
	cmd.Env = append(envWithout(os.Environ(), "SHELL", "HOME", "KRB5CCNAME", "STUDIO_GO_SERVER_BIN", "STUDIO_RUN_PORT"),
		"SHELL=/bin/bash", "HOME="+home, "STUDIO_GO_SERVER=1", "STUDIO_DEFAULT_KB="+t.TempDir())
	return cmd, data
}

// inTerminal runs the calling test again in a process that leads a session
// with a pseudo-terminal as its controlling terminal, and fails with what
// that run printed unless it passed.
func inTerminal(t *testing.T) {
	t.Helper()
	master, err := os.OpenFile("/dev/ptmx", os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		t.Skip("no pseudo-terminals here:", err)
	}
	defer master.Close()
	var n uint32
	if err := control(master, func(fd int) error {
		if err := unix.IoctlSetPointerInt(fd, unix.TIOCSPTLCK, 0); err != nil {
			return err
		}
		n, err = unix.IoctlGetUint32(fd, unix.TIOCGPTN)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	slave, err := os.OpenFile("/dev/pts/"+strconv.Itoa(int(n)), os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		t.Fatal(err)
	}
	// What is written to the terminal is read, so that nothing blocks on it.
	go func() { _, _ = io.Copy(io.Discard, master) }()

	var out bytes.Buffer
	cmd := exec.Command(os.Args[0], "-test.run=^"+t.Name()+"$", "-test.v", "-test.count=1")
	cmd.Env = append(os.Environ(), terminalOwner+"=1")
	cmd.Stdout, cmd.Stderr = &out, &out
	cmd.ExtraFiles = []*os.File{slave}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Setctty: true, Ctty: 3}
	err = cmd.Start()
	slave.Close()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Wait(); err != nil {
		t.Fatalf("in a terminal: %v\n%s", err, out.String())
	}
}

// ownsTerminal fails unless this process has a controlling terminal whose
// foreground group is its own, as a window started from a terminal does.
func ownsTerminal(t *testing.T) {
	t.Helper()
	tty, err := os.OpenFile("/dev/tty", os.O_RDWR, 0)
	if err != nil {
		t.Fatal("the stand-in window has no terminal:", err)
	}
	defer tty.Close()
	var fg int
	if err := control(tty, func(fd int) (err error) { fg, err = unix.IoctlGetInt(fd, unix.TIOCGPGRP); return err }); err != nil {
		t.Fatal(err)
	}
	if fg != unix.Getpgrp() {
		t.Fatalf("the terminal's foreground group is %d, not the stand-in window's %d", fg, unix.Getpgrp())
	}
}

func control(f *os.File, fn func(fd int) error) error {
	rc, err := f.SyscallConn()
	if err != nil {
		return err
	}
	var ferr error
	if err := rc.Control(func(fd uintptr) { ferr = fn(int(fd)) }); err != nil {
		return err
	}
	return ferr
}

// groupState lists the processes in a process group with their state (T is
// stopped).
func groupState(pgid int) string {
	stats, _ := filepath.Glob("/proc/[0-9]*/stat")
	var b strings.Builder
	for _, st := range stats {
		raw, err := os.ReadFile(st)
		if err != nil {
			continue
		}
		s := string(raw)
		end := strings.LastIndexByte(s, ')')
		f := strings.Fields(s[end+1:])
		if end < 0 || len(f) < 3 || f[2] != strconv.Itoa(pgid) {
			continue
		}
		fmt.Fprintf(&b, "  %s %s\n", f[0], strings.TrimSpace(s[:end+1]))
	}
	return b.String()
}
