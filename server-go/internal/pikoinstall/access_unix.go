//go:build !windows

package pikoinstall

import (
	"os/exec"
	"syscall"

	"golang.org/x/sys/unix"
)

// canWrite asks whether this account may write f, writing nothing.
func canWrite(f string) bool { return unix.Access(f, unix.W_OK) == nil }

// ownSession starts cmd in a session of its own: it has no terminal to
// take, and a signal to the Studio's group does not reach it.
func ownSession(cmd *exec.Cmd) { cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true} }

// stillRunning is whether the piko command started as process pid, in a
// session of its own (ownSession), is still running: a process of this
// account that leads its own session's group. A process id taken by
// another program since is rarely one.
func stillRunning(pid int) bool {
	if pid <= 0 || syscall.Kill(pid, 0) != nil {
		return false
	}
	g, err := syscall.Getpgid(pid)
	return err == nil && g == pid
}
