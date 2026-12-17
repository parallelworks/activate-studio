package memlimit

import (
	"context"
	"errors"
	"log/slog"
	"math"
	"os"
	"strconv"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

// alive says whether the server id names is still running.
func aliveID(id string) bool {
	p, s, ok := strings.Cut(id, ".")
	if !ok {
		return false
	}
	pid, err := strconv.Atoi(p)
	if err != nil {
		return false
	}
	start, _ := strconv.ParseUint(s, 10, 64)
	return pid > 0 && procStart(pid) == start
}

// Govern keeps the server and every process it started under the limit,
// until ctx ends, reading the limit again each time it looks (Set changes
// it). Twice a second it adds up the memory they hold of their own
// (status), and when the sum is over the limit, or the computer itself is
// close to stalling while the Studio holds a good part of it, it stops one
// of the programs the server started, with everything below it (pick says
// which). The program's owner learns of it through its Handle: the index
// runs a stopped indexing program again with fewer workers, a terminal or
// a page being drawn says why it ended. The server itself is never stopped;
// what it does itself waits (Busy) near the limit.
//
// The server is made the subreaper of what it starts, so a process that
// leaves its parent (pw code's daemon, a job a terminal leaves running)
// stays below the server, counted, instead of moving to init. What a
// server that died left behind is found by its environment (ServerEnv):
// its services and indexing programs are stopped, as this server starts
// its own, and the rest (pw code's daemon, a person's jobs) governed.
func Govern(ctx context.Context, log *slog.Logger) {
	self, uid := os.Getpid(), os.Getuid()
	selfGroup := syscall.Getpgrp()
	if _, _, ok := Snapshot(self); !ok {
		if Limit() > 0 {
			log.Info("memory limit: the processes the server starts cannot be measured here, so only its index workers keep to it", "limit", Describe())
		}
		return
	}
	me := os.Getenv(ServerEnv)
	// Twice a second, and ten times a second near the limit, where a
	// program growing fast would get far past it between two looks.
	const slow, fast = 500 * time.Millisecond, 100 * time.Millisecond
	tick := time.NewTicker(slow)
	defer tick.Stop()
	var (
		adopted                 bool
		limit                   uint64 = math.MaxUint64
		calm, warned, lastClaim time.Time
		stopping                = map[procKey]bool{}
		prev                    = map[procKey]uint64{}
		seenBelow               = map[procKey]bool{}
		zombies                 = map[procKey]time.Time{}
		refused                 = map[procKey]bool{}
		roots                   = map[int]uint64{} // pid: its start time
		swept                   bool
	)
	for {
		if l := Limit(); l != limit {
			limit = l
			retuneServer(l)
			if l > 0 {
				log.Info("memory limit", "limit", Describe())
			} else {
				log.Info("memory limit: none")
			}
		}
		if limit == 0 {
			publish(Usage{})
			select {
			case <-ctx.Done():
				return
			case <-time.After(2 * time.Second):
			}
			continue
		}
		if !adopted {
			adopted = true
			if err := unix.Prctl(unix.PR_SET_CHILD_SUBREAPER, 1, 0, 0, 0); err != nil {
				log.Warn("memory limit: processes that leave the programs the server starts are not counted", "err", err.Error())
			}
		}
		// What a server that died left behind, looked for now and then: it
		// means reading every process of this account.
		if me != "" && time.Since(lastClaim) > 10*time.Second {
			lastClaim = time.Now()
			found := leftovers(me, uid)
			if !swept {
				swept = true
				for _, l := range found {
					if l.class == Service || l.class == Index {
						killTree(l.pid, selfGroup, uid)
						log.Info("memory limit: stopped what a Studio that ended left running", "program", l.name, "pid", l.pid, "class", l.class.String())
					}
				}
				found = leftovers(me, uid)
			}
			clear(roots)
			for _, l := range found {
				roots[l.pid] = l.start
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
		since := time.Now()
		selfMem, below, ok := Snapshot(self)
		if !ok {
			continue
		}
		top := map[int]bool{}
		for pid, start := range roots {
			// Its id may be another process's now.
			s, ok := readStat(pid)
			if !ok || s.start != start {
				delete(roots, pid)
				continue
			}
			top[pid] = true
			_, more, _ := Snapshot(pid)
			below = append(below, proc(pid, s))
			for _, p := range more {
				if p.PID != self {
					below = append(below, p)
				}
			}
		}
		alive := map[int]bool{}
		live := map[procKey]bool{}
		for _, p := range below {
			alive[p.PID] = true
			live[procKey{p.PID, p.Start}] = true
		}
		forget(alive, since)
		reapAdopted(self, below, seenBelow, live, zombies)
		for k := range refused {
			if !live[k] {
				delete(refused, k)
			}
		}
		total := selfMem
		us := units(self, below, top)
		next := map[procKey]uint64{}
		kept := us[:0]
		byClass := map[string]uint64{}
		for _, u := range us {
			k := procKey{u.PID, startOf(u)}
			total += u.RSS
			byClass[u.Class.String()] += u.RSS
			next[k] = u.RSS
			u.Grew = int64(u.RSS) - int64(prev[k])
			// Not the Studio's to stop: another account's process, as
			// sudo in a terminal runs, or one that refused before.
			if refused[k] || len(u.Procs) > 0 && u.Procs[0].UID != uid {
				continue
			}
			kept = append(kept, u)
		}
		prev = next
		// The computer close to stalling: little memory left to take
		// without reclaiming, or processes already waiting on memory. It
		// is the Studio's to act on only when the Studio holds a good part
		// of its limit; otherwise stopping its work would not help.
		avail, short := available()
		psi := pressure()
		stalling := avail < short || psi >= stallPressure
		low := stalling && total >= limit/2
		publish(Usage{Studio: total, Server: selfMem, ByClass: byClass, Low: stalling, Yield: low, Pressure: psi, Available: avail})
		if total >= limit/4*3 || stalling {
			tick.Reset(fast)
		} else {
			tick.Reset(slow)
		}
		// A program stopped gives its memory back as it exits: until it
		// has, measuring again would stop a second one for it.
		for k := range stopping {
			if !live[k] || zombieOf(below, k.pid) {
				delete(stopping, k)
			}
		}
		if len(stopping) > 0 && time.Now().Before(calm) {
			continue
		}
		clear(stopping)
		// Stopped a sixteenth short of the limit: a program that grows
		// between two passes is caught before the Studio crosses it.
		i := pick(kept, selfMem, total, StopLine(limit), low)
		cause := CauseLimit
		if low && total <= StopLine(limit) {
			cause = CauseComputer
		}
		// Work of the server's own waiting for room indexing holds: the
		// indexing pass yields to it.
		if w := Wanted(); i < 0 && w > 0 && total+w > StopLine(limit) {
			i, cause = largest(kept, Index), CauseRoom
		}
		if i < 0 {
			if total > limit && time.Since(warned) > time.Minute {
				log.Warn("memory limit: the Studio is over its limit, and nothing it started can be stopped; the server holds back new work of its own", "server", Bytes(selfMem), "studio", Bytes(total), "limit", Bytes(limit))
				warned = time.Now()
			}
			continue
		}
		u := kept[i]
		name := shownName(u.PID, u.Name) // read before it is gone
		if err := stop(u, selfGroup, uid); err != nil {
			if !errors.Is(err, syscall.ESRCH) {
				refused[procKey{u.PID, startOf(u)}] = true
				log.Warn("memory limit: could not stop a program the server started", "program", name, "pid", u.PID, "err", err.Error())
			}
			continue
		}
		noteStop(Stop{PID: u.PID, Name: name, Class: u.Class, RSS: u.RSS, Total: total, Limit: limit, Low: cause == CauseComputer, Cause: cause, Work: byClass[Work.String()], At: time.Now()})
		log.Warn("memory limit: stopped a program the server started", "program", name, "class", u.Class.String(), "pid", u.PID, "rss", Bytes(u.RSS), "studio", Bytes(total), "limit", Bytes(limit), "cause", cause)
		for _, p := range append(u.Procs, u.Also...) {
			stopping[procKey{p.PID, p.Start}] = true
		}
		calm = time.Now().Add(2 * time.Second)
	}
}

// stallPressure is the share of time processes waited on memory over the
// last ten seconds (pressure) from which the computer is stalling.
const stallPressure = 10.0

func startOf(u unit) uint64 {
	if len(u.Procs) > 0 {
		return u.Procs[0].Start
	}
	return 0
}

// stop kills unit u: its process group when it leads one of its own, and
// every process below it, which includes helpers in groups of their own
// and processes that left for a session of their own.
func stop(u unit, selfGroup, uid int) error {
	var err error
	if u.PGID == u.PID && u.PGID != selfGroup && !u.GroupShared {
		err = syscall.Kill(-u.PGID, syscall.SIGKILL)
	} else {
		err = syscall.Kill(u.PID, syscall.SIGKILL)
	}
	if err != nil {
		return err
	}
	for _, p := range append(u.Procs, u.Also...) {
		if p.PID != u.PID && !p.Zombie && p.UID == uid {
			syscall.Kill(p.PID, syscall.SIGKILL)
		}
	}
	return nil
}

// killTree stops process pid and everything below it.
func killTree(pid, selfGroup, uid int) {
	s, ok := readStat(pid)
	if !ok {
		return
	}
	_, below, _ := Snapshot(pid)
	stop(unit{PID: pid, PGID: s.pgid, Procs: append([]Proc{proc(pid, s)}, below...)}, selfGroup, uid)
}

type leftover struct {
	pid   int
	start uint64
	name  string
	class Class
}

// leftovers is the topmost processes of this account a server other than
// me started that is no longer running: each with everything below it.
func leftovers(me string, uid int) []leftover {
	every := all()
	// Never the server itself or what it runs under: a server started
	// from a terminal or by pw code of a Studio that ended carries that
	// Studio's id too.
	mine := map[int]bool{}
	for pid := os.Getpid(); pid > 1 && !mine[pid]; pid = every[pid].ppid {
		mine[pid] = true
	}
	ids := map[int]string{}
	for pid := range every {
		if mine[pid] {
			continue
		}
		if v := environ(pid)[ServerEnv]; v != "" && v != me {
			ids[pid] = v
		}
	}
	var procs []Proc
	for pid := range ids {
		procs = append(procs, Proc{PID: pid, PPID: every[pid].ppid, Name: every[pid].name, Start: every[pid].start})
	}
	noteTags(procs)
	dead := map[string]bool{}
	var out []leftover
	for _, p := range procs {
		id := ids[p.PID]
		// Topmost: its parent is not of the same server.
		if ids[p.PPID] == id {
			continue
		}
		d, ok := dead[id]
		if !ok {
			d = !aliveID(id)
			dead[id] = d
		}
		if !d || every[p.PID].zombie {
			continue
		}
		if _, u, _ := status(p.PID); u != uid {
			continue
		}
		out = append(out, leftover{pid: p.PID, start: p.Start, name: p.Name, class: classOf(p)})
	}
	return out
}

// reapAdopted waits for the processes the server adopted as subreaper
// once they exit: those first seen below another parent, which no
// exec.Cmd of the server waits for. A child of the server never seen
// below another parent is its exec.Cmd's to wait for, however late (its
// owner may still be reading a pipe a grandchild keeps open), so it is
// left for ten minutes before it counts as adopted unseen.
func reapAdopted(self int, below []Proc, seenBelow, live map[procKey]bool, zombie map[procKey]time.Time) {
	for _, p := range below {
		k := procKey{p.PID, p.Start}
		if p.PPID != self {
			seenBelow[k] = true
			continue
		}
		if !p.Zombie {
			continue
		}
		since, ok := zombie[k]
		if !ok {
			since = time.Now()
			zombie[k] = since
		}
		if seenBelow[k] || time.Since(since) > adoptedUnseen {
			var ws syscall.WaitStatus
			syscall.Wait4(p.PID, &ws, syscall.WNOHANG, nil)
		}
	}
	for k := range seenBelow {
		if !live[k] {
			delete(seenBelow, k)
		}
	}
	for k := range zombie {
		if !live[k] {
			delete(zombie, k)
		}
	}
}

// adoptedUnseen is how long a child of the server stays a zombie before it
// is waited for as one adopted unseen.
const adoptedUnseen = 10 * time.Minute

func zombieOf(below []Proc, pid int) bool {
	for _, p := range below {
		if p.PID == pid {
			return p.Zombie
		}
	}
	return false
}
