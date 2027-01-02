//go:build linux || darwin || freebsd || netbsd || openbsd || dragonfly

package extract

import (
	"os/exec"

	"golang.org/x/sys/unix"
)

// lowNice is the nice value of a helper at a low priority: the lowest.
const lowNice = 19

func lowBeforeStart(*exec.Cmd) {}

// lowAfterStart gives the helper's process group (a helper runs in one of
// its own) the lowest priority, so a script and what it starts go with it.
func lowAfterStart(cmd *exec.Cmd) {
	if cmd.Process == nil {
		return
	}
	unix.Setpriority(unix.PRIO_PGRP, cmd.Process.Pid, lowNice)
}

// LowerPriority gives this process the lowest priority: the extraction
// child that reads the remaining pages of a document, with the helpers it
// starts. In a process group of its own, as the index starts it, the
// whole group, every thread; else this process.
func LowerPriority() {
	if unix.Getpgrp() == unix.Getpid() {
		unix.Setpriority(unix.PRIO_PGRP, 0, lowNice)
		return
	}
	unix.Setpriority(unix.PRIO_PROCESS, 0, lowNice)
}
