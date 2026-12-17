//go:build linux || darwin

package memlimit

import (
	"errors"
	"syscall"
)

// stop kills unit u: its process group when it leads one of its own, and
// every process below it, which includes helpers in groups of their own
// and processes that left for a session of their own.
func stop(u unit, uid int) error {
	var err error
	if u.PGID == u.PID && u.PGID != syscall.Getpgrp() {
		err = syscall.Kill(-u.PGID, syscall.SIGKILL)
	} else {
		err = syscall.Kill(u.PID, syscall.SIGKILL)
	}
	if err != nil {
		return err
	}
	for _, p := range u.Procs {
		if p.PID != u.PID && !p.Zombie && p.UID == uid {
			syscall.Kill(p.PID, syscall.SIGKILL)
		}
	}
	return nil
}

// exited reports whether err says the process was already gone.
func exited(err error) bool { return errors.Is(err, syscall.ESRCH) }
