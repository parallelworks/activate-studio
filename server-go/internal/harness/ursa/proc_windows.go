//go:build windows

package ursa

import (
	"os"
	"os/exec"
)

func ownGroup(cmd *exec.Cmd) {}

// endGroup ends the process; Windows has no process groups to signal.
func endGroup(pid int, hard bool) {
	if p, err := os.FindProcess(pid); err == nil {
		_ = p.Kill()
	}
}

// isDashboard: a process id cannot be told for a dashboard's here, so one
// left behind is left alone.
func isDashboard(pid int) bool { return false }
