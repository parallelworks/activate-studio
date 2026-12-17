package memlimit

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

// Govern keeps the server and every process it started under limit, until
// ctx ends. Twice a second it adds up the memory they hold of their own
// (status), and when the sum is over the limit, or the computer itself is
// close to running out, it stops one of the programs the server started,
// with everything below it (pick says which). The program's owner learns
// of it through its Handle: the index runs a stopped indexing program
// again with fewer workers, and a page being drawn is answered with an
// error. The server itself is never stopped.
//
// The server is made the subreaper of what it starts, so a process that
// leaves its parent (a daemon pw starts, a job a terminal leaves running)
// stays below the server, counted, instead of moving to init.
func Govern(ctx context.Context, limit uint64, log *slog.Logger) {
	if limit == 0 {
		return
	}
	self, uid := os.Getpid(), os.Getuid()
	selfGroup := syscall.Getpgrp()
	if _, _, ok := Snapshot(self); !ok {
		log.Info("memory limit: the processes the server starts cannot be measured here, so only its index workers keep to it", "limit", Describe())
		return
	}
	if err := unix.Prctl(unix.PR_SET_CHILD_SUBREAPER, 1, 0, 0, 0); err != nil {
		log.Warn("memory limit: processes that leave the programs the server starts are not counted", "err", err.Error())
	}
	// Below this much available memory the computer is close to stalling,
	// whatever the Studio's own share.
	floor := max(512<<20, meminfo("MemTotal:")*3/100)
	log.Info("memory limit", "limit", Describe())
	// Twice a second, and ten times a second near the limit, where a
	// program growing fast would get far past it between two looks.
	const slow, fast = 500 * time.Millisecond, 100 * time.Millisecond
	tick := time.NewTicker(slow)
	defer tick.Stop()
	var calm, warned time.Time
	stopping := map[int]bool{}
	prev := map[int]uint64{}
	seenBelow := map[int]bool{}
	zombie := map[int]time.Time{}
	refused := map[int]bool{}
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
		selfMem, below, ok := Snapshot(self)
		if !ok {
			continue
		}
		alive := map[int]bool{}
		for _, p := range below {
			alive[p.PID] = true
		}
		forget(alive)
		reapAdopted(self, below, seenBelow, zombie, alive)
		for pid := range refused {
			if !alive[pid] {
				delete(refused, pid)
			}
		}
		total := selfMem
		us := units(self, below)
		next := map[int]uint64{}
		kept := us[:0]
		for _, u := range us {
			total += u.RSS
			next[u.PID] = u.RSS
			u.Grew = int64(u.RSS) - int64(prev[u.PID])
			// Not the Studio's to stop: another account's process, as
			// sudo in a terminal runs, or one that refused before.
			if refused[u.PID] || len(u.Procs) > 0 && u.Procs[0].UID != uid {
				continue
			}
			kept = append(kept, u)
		}
		prev = next
		low := meminfo("MemAvailable:") < floor
		if total >= limit/4*3 || low {
			tick.Reset(fast)
		} else {
			tick.Reset(slow)
		}
		// A program stopped gives its memory back as it exits: until it
		// has, measuring again would stop a second one for it.
		for pid := range stopping {
			if !alive[pid] || zombieOf(below, pid) {
				delete(stopping, pid)
			}
		}
		if len(stopping) > 0 && time.Now().Before(calm) {
			continue
		}
		clear(stopping)
		i := pick(kept, selfMem, total, limit, low)
		if i < 0 {
			if total > limit && time.Since(warned) > time.Minute {
				log.Warn("memory limit: the Studio is over its limit, and nothing it started can be stopped", "server", Bytes(selfMem), "studio", Bytes(total), "limit", Bytes(limit))
				warned = time.Now()
			}
			continue
		}
		u := kept[i]
		if err := stop(u, selfGroup, uid); err != nil {
			if !errors.Is(err, syscall.ESRCH) {
				refused[u.PID] = true
				log.Warn("memory limit: could not stop a program the server started", "program", u.Name, "pid", u.PID, "err", err.Error())
			}
			continue
		}
		noteStop(Stop{PID: u.PID, Name: u.Name, Class: u.Class, RSS: u.RSS, Total: total, Limit: limit, Low: low && total <= limit, At: time.Now()})
		log.Warn("memory limit: stopped a program the server started", "program", u.Name, "class", u.Class.String(), "pid", u.PID, "rss", Bytes(u.RSS), "studio", Bytes(total), "limit", Bytes(limit), "computerLow", low)
		for _, p := range u.Procs {
			stopping[p.PID] = true
		}
		calm = time.Now().Add(2 * time.Second)
	}
}

// stop kills unit u: its process group when it leads one of its own, and
// every process below it, which includes helpers in groups of their own
// and processes that left for a session of their own.
func stop(u unit, selfGroup, uid int) error {
	var err error
	if u.PGID == u.PID && u.PGID != selfGroup {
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

// reapAdopted waits for the processes the server adopted as subreaper
// once they exit, which no exec.Cmd of the server waits for: a process
// first seen below another parent, or one left unwaited for ten seconds.
// The server's own children are waited by their exec.Cmd.
func reapAdopted(self int, below []Proc, seenBelow map[int]bool, zombie map[int]time.Time, alive map[int]bool) {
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

func zombieOf(below []Proc, pid int) bool {
	for _, p := range below {
		if p.PID == pid {
			return p.Zombie
		}
	}
	return false
}
