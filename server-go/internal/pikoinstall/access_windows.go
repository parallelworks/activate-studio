//go:build windows

package pikoinstall

import (
	"os"
	"os/exec"
)

// canWrite on Windows: the file or folder is there and not read-only.
func canWrite(f string) bool {
	fi, err := os.Stat(f)
	return err == nil && (fi.IsDir() || fi.Mode().Perm()&0o200 != 0)
}

// ownSession: a Windows process has no terminal to take.
func ownSession(*exec.Cmd) {}

// stillRunning is whether process pid is still running.
func stillRunning(pid int) bool {
	if pid <= 0 {
		return false
	}
	p, err := os.FindProcess(pid)
	if err != nil {
		return false
	}
	p.Release()
	return true
}
