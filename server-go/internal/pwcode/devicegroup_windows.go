//go:build windows

package pwcode

import (
	"os"
	"os/exec"
)

func ownGroup(cmd *exec.Cmd) {}

// endGroup ends the process by its PID; Windows has no process groups to
// signal.
func endGroup(pid int) {
	if pid <= 0 {
		return
	}
	if p, err := os.FindProcess(pid); err == nil {
		_ = p.Kill()
	}
}
