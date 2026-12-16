//go:build !windows

package pwcode

import (
	"os/exec"
	"syscall"
)

// ownGroup starts cmd in a process group of its own, so endGroup ends it
// and what it started by its one PID.
func ownGroup(cmd *exec.Cmd) { cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true} }

// endGroup sends SIGTERM to the process group led by pid.
func endGroup(pid int) {
	if pid > 0 {
		_ = syscall.Kill(-pid, syscall.SIGTERM)
	}
}
