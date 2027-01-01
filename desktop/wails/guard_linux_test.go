package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// The guard is the running program, so a file replaced at the shell's path
// (an update or a rollback under a running window) is not what runs.
func TestGuardRunsThisProgram(t *testing.T) {
	cmd := exec.Command("/bin/bash", "studio-run.sh", "--once")
	guardCommand(cmd)
	if cmd.Path != "/proc/self/exe" {
		t.Errorf("the guard runs %s, want /proc/self/exe", cmd.Path)
	}
	if len(cmd.Args) < 4 || cmd.Args[1] != "--guard" || cmd.Args[2] != "/bin/bash" || cmd.Args[3] != "studio-run.sh" {
		t.Errorf("guard arguments %q", cmd.Args)
	}
}

// The guard, told to stop (the shell's own end sends it TERM), gives the
// server the same limits as the shell's stop: up to 30 s once the stage
// shows it stopping, 5 s where it wrote none.
func TestTheGuardGivesAStoppingServerTheLongerLimit(t *testing.T) {
	if testing.Short() {
		t.Skip("waits out the guard's 5 s")
	}
	for _, frozen := range []bool{true, false} {
		stage := filepath.Join(t.TempDir(), "server-stopping.json")
		server := stoppingServer(stage, frozen)
		if !frozen {
			// Past the 5 s a server that says nothing gets.
			server.Args[2] = strings.Replace(server.Args[2], "sleep 1.5", "sleep 6.5", 1)
		}
		guard := exec.Command(os.Args[0], append([]string{"--guard"}, server.Args...)...)
		guard.Env = server.Env
		// A session of its own: the guard ends its whole group.
		guard.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
		if err := guard.Start(); err != nil {
			t.Fatal(err)
		}
		defer syscall.Kill(-guard.Process.Pid, syscall.SIGKILL)
		for end := time.Now().Add(5 * time.Second); ; time.Sleep(20 * time.Millisecond) {
			if _, err := os.Stat(stage + ".up"); err == nil {
				break
			}
			if time.Now().After(end) {
				t.Fatal("the server under the guard did not start")
			}
		}
		t0 := time.Now()
		_ = guard.Process.Signal(syscall.SIGTERM)
		_ = guard.Wait()
		took := time.Since(t0)
		_, err := os.Stat(stage + ".ended")
		switch {
		case frozen && (took < 4*time.Second || took > 7*time.Second):
			t.Errorf("the guard ended a server that wrote no stage after %v", took)
		case !frozen && err != nil:
			t.Errorf("the guard ended a stopping server after %v, before it had stored what it saved", took)
		}
	}
}
