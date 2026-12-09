//go:build windows

package updates

import (
	"os"
	"os/exec"
	"syscall"

	"golang.org/x/sys/windows"
)

func accessOK(p string, mode uint32) bool { _, err := os.Stat(p); return err == nil }

// detach starts cmd outside this process's Job Object (the window puts the
// server in one that ends with it) and with no console window of its own, so
// the helper that replaces the app outlives the app.
func detach(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{
		HideWindow: true,
		CreationFlags: windows.CREATE_BREAKAWAY_FROM_JOB | windows.DETACHED_PROCESS |
			windows.CREATE_NEW_PROCESS_GROUP | windows.CREATE_NO_WINDOW,
	}
}
