package memlimit

import (
	"context"
	"log/slog"
	"os"
	"time"
)

// Govern keeps the server and every process it started under limit, until
// ctx ends. Twice a second it adds up the memory they hold of their own
// (Snapshot), and when the sum is over the limit, or the computer itself
// is close to running out, it stops one of the programs the server
// started, with everything below it (pick says which). The program's
// owner learns of it through its Handle: the index runs a stopped indexing
// program again with fewer workers, and a page being drawn is answered
// with an error. The server itself is never stopped.
//
// Each system adds what it can (adopt): on Linux the server becomes the
// subreaper of what it starts, so a process that leaves its parent stays
// counted; on Windows everything the server starts runs in a job whose
// memory the system caps at what the limit leaves after the server
// (retune), so the Governor stops programs before that line and the
// system holds it; on macOS a process that leaves its parent is followed
// by Snapshot.
func Govern(ctx context.Context, limit uint64, log *slog.Logger) {
	if limit == 0 {
		return
	}
	self, uid := os.Getpid(), owner()
	if _, _, ok := Snapshot(self); !ok {
		log.Info("memory limit: the processes the server starts cannot be measured here, so only its index workers keep to it", "limit", Describe())
		return
	}
	// With a hard line at the limit, the Governor stops programs an
	// eighth below it, so a program is stopped whole before the kernel
	// refuses one of them memory.
	line := limit
	if adopt(ctx, limit, log) {
		line = limit - limit/8
	}
	// Below this much available memory the computer is close to stalling,
	// whatever the Studio's own share.
	floor := max(512<<20, physical()*3/100)
	log.Info("memory limit", "limit", Bytes(limit))
	// Twice a second, and ten times a second near the limit, where a
	// program growing fast would get far past it between two looks.
	const slow, fast = 500 * time.Millisecond, 100 * time.Millisecond
	tick := time.NewTicker(slow)
	defer tick.Stop()
	var calm, warned time.Time
	stopping := map[int]bool{}
	prev := map[int]uint64{}
	refused := map[int]bool{}
	tend := tender()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		case <-nudge:
		}
		selfMem, below, ok := Snapshot(self)
		if !ok {
			continue
		}
		retune(limit, selfMem)
		alive := map[int]bool{}
		for _, p := range below {
			alive[p.PID] = true
		}
		forget(alive)
		tend(self, below, alive)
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
		avail, known := available()
		low := known && avail < floor
		if total >= line/4*3 || low {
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
		i := pick(kept, selfMem, total, line, low)
		if i < 0 {
			if total > line && time.Since(warned) > time.Minute {
				log.Warn("memory limit: the Studio is over its limit, and nothing it started can be stopped", "server", Bytes(selfMem), "studio", Bytes(total), "limit", Bytes(limit))
				warned = time.Now()
			}
			continue
		}
		u := kept[i]
		if err := stop(u, uid); err != nil {
			if !exited(err) {
				refused[u.PID] = true
				log.Warn("memory limit: could not stop a program the server started", "program", u.Name, "pid", u.PID, "err", err.Error())
			}
			continue
		}
		noteStop(Stop{PID: u.PID, Name: u.Name, Class: u.Class, RSS: u.RSS, Total: total, Limit: limit, Low: low && total <= line, At: time.Now()})
		log.Warn("memory limit: stopped a program the server started", "program", u.Name, "class", u.Class.String(), "pid", u.PID, "rss", Bytes(u.RSS), "studio", Bytes(total), "limit", Bytes(limit), "computerLow", low)
		for _, p := range u.Procs {
			stopping[p.PID] = true
		}
		calm = time.Now().Add(2 * time.Second)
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
