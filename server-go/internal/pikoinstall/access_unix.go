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
