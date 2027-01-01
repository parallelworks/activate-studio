//go:build !windows

package main

// The server runs in a session of its own, which also makes it the leader
// of a process group of its own, so the shell can end it and everything it
// started with one signal to the group. A group alone is not enough: a
// window started from a terminal would leave that terminal the server's
// controlling terminal, with the server's group in the background, and
// anything the server starts that takes the terminal (an interactive login
// shell, a prompt on /dev/tty) stops the whole group with SIGTTIN or SIGTTOU
// (#1099). In a session of its own, as when the window is opened from the
// desktop, there is no terminal to take.

import (
	"os/exec"
	"syscall"
	"time"
)

type serverProcess struct {
	cmd  *exec.Cmd
	pgid int
	done chan struct{}
	// stage is the file the server says its stop in (stopstage.go), and
	// since when the process was started.
	stage string
	since time.Time
}

func startServerProcess(cmd *exec.Cmd, stage string) (*serverProcess, error) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	setParentDeathSignal(cmd.SysProcAttr)
	guardCommand(cmd)
	since := time.Now()
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	// setsid makes the child the leader of a new group, whose id is its pid.
	return &serverProcess{cmd: cmd, pgid: cmd.Process.Pid, done: make(chan struct{}), stage: stage, since: since}, nil
}

// exited is called by the supervisor once Wait returns.
func (p *serverProcess) exited() { close(p.done) }

// stop asks the group to end (TERM: the server drains and stops), then
// kills what is left: after stopNoStage where the server wrote no stage by
// then, else after stopStaged (waitStopped).
func (p *serverProcess) stop() {
	term := time.Now()
	_ = syscall.Kill(-p.pgid, syscall.SIGTERM)
	waitStopped(p.done, p.stage, p.since, term)
	p.killTree()
}

// killTree ends every process still in the group, the server's helpers
// included, even after the server itself exited.
func (p *serverProcess) killTree() { _ = syscall.Kill(-p.pgid, syscall.SIGKILL) }

func (p *serverProcess) close() {}
