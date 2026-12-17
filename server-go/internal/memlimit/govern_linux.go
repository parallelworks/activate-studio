package memlimit

import (
	"context"
	"log/slog"
	"os"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

// adopt makes the server the subreaper of what it starts, so a process
// that leaves its parent (a daemon pw starts, a job a terminal leaves
// running) stays below the server, counted, instead of moving to init.
// Linux gives no hard line an account can set without a control group, so
// it reports none.
func adopt(ctx context.Context, limit uint64, log *slog.Logger) bool {
	if err := unix.Prctl(unix.PR_SET_CHILD_SUBREAPER, 1, 0, 0, 0); err != nil {
		log.Warn("memory limit: processes that leave the programs the server starts are not counted", "err", err.Error())
	}
	return false
}

func owner() int { return os.Getuid() }

func physical() uint64 { return meminfo("MemTotal:") }

func available() (uint64, bool) {
	n := meminfo("MemAvailable:")
	return n, n > 0
}

// tender waits for the processes the server adopted as subreaper once
// they exit, which no exec.Cmd of the server waits for: a process first
// seen below another parent, or one left unwaited for ten seconds. The
// server's own children are waited by their exec.Cmd.
func tender() func(self int, below []Proc, alive map[int]bool) {
	seenBelow := map[int]bool{}
	zombie := map[int]time.Time{}
	return func(self int, below []Proc, alive map[int]bool) {
		for _, p := range below {
			if p.PPID != self {
				seenBelow[p.PID] = true
				continue
			}
			if !p.Zombie {
				continue
			}
			since, ok := zombie[p.PID]
			if !ok {
				zombie[p.PID] = time.Now()
				since = time.Now()
			}
			if seenBelow[p.PID] || time.Since(since) > 10*time.Second {
				var ws syscall.WaitStatus
				syscall.Wait4(p.PID, &ws, syscall.WNOHANG, nil)
			}
		}
		for pid := range seenBelow {
			if !alive[pid] {
				delete(seenBelow, pid)
			}
		}
		for pid := range zombie {
			if !alive[pid] {
				delete(zombie, pid)
			}
		}
	}
}

// FollowParent has nothing to do on Linux: the server starts its programs
// with a parent-death signal (index.parentDeath).
func FollowParent() {}

// retune has no hard line to move on Linux.
func retune(limit, server uint64) {}

// nudge never fires here: the Governor looks on its own clock.
var nudge chan struct{}
