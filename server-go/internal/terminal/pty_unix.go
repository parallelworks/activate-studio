//go:build !windows

package terminal

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"

	"github.com/creack/pty"
	"golang.org/x/sys/unix"
)

// localShell is the user's login shell: $SHELL, else /bin/sh, as a login.
func localShell() *exec.Cmd {
	shell := os.Getenv("SHELL")
	if !filepath.IsAbs(shell) {
		shell = "/bin/sh"
	}
	return exec.Command(shell, "-l")
}

// unixPTY is a program on a PTY.
type unixPTY struct {
	*os.File
	cmd *exec.Cmd
}

// startPTY starts cmd on a new pseudo-terminal of the given size.
func startPTY(cmd *exec.Cmd, size winsize) (ptyProc, error) {
	f, err := pty.StartWithSize(cmd, &pty.Winsize{Cols: size.Cols, Rows: size.Rows})
	if err != nil {
		return nil, err
	}
	return &unixPTY{File: f, cmd: cmd}, nil
}

func (p *unixPTY) Resize(size winsize) error {
	return pty.Setsize(p.File, &pty.Winsize{Cols: size.Cols, Rows: size.Rows})
}

func (p *unixPTY) Wait() int {
	var ee *exec.ExitError
	switch err := p.cmd.Wait(); {
	case errors.As(err, &ee):
		return ee.ExitCode()
	case err != nil:
		return -1
	}
	return 0
}

// Pid is the program's process id, 0 before it started.
func (p *unixPTY) Pid() int {
	if p.cmd.Process == nil {
		return 0
	}
	return p.cmd.Process.Pid
}

func (p *unixPTY) Kill() {
	if p.cmd.Process != nil {
		_ = p.cmd.Process.Kill()
	}
}

// ForegroundIsOwn is whether the PTY's foreground process group is the
// program's own: a shell with job control gives the terminal to each
// program it runs in front, and takes it back when that one ends. Read
// through the file's raw connection, which leaves it non-blocking (Fd
// would not).
func (p *unixPTY) ForegroundIsOwn() bool {
	pid := p.Pid()
	if pid == 0 {
		return false
	}
	rc, err := p.File.SyscallConn()
	if err != nil {
		return false
	}
	var pgrp int
	var ioErr error
	if err := rc.Control(func(fd uintptr) { pgrp, ioErr = unix.IoctlGetInt(int(fd), unix.TIOCGPGRP) }); err != nil || ioErr != nil {
		return false
	}
	return pgrp == pid
}
