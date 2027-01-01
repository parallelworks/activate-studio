package memlimit

import (
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

// IndexWriterEnv marks a program that writes in an index folder, with the
// data folder (INDEX_BASE) of the Studio that started it: each program the
// index starts carries it, and what that program starts (the extraction
// helpers) inherits it. Where the system does not end such a program with
// the server that started it (macOS has no parent-death signal), one left
// running would write in the index folder beside the next Studio:
// EndLeftIndexWriters ends it.
const IndexWriterEnv = "STUDIO_INDEX_WRITER"

// IndexWriterMark is IndexWriterEnv's value for the data folder indexBase.
func IndexWriterMark(indexBase string) string {
	if abs, err := filepath.Abs(indexBase); err == nil {
		indexBase = abs
	}
	return filepath.Clean(indexBase)
}

// procEntry is a process as EndLeftIndexWriters reads the process table.
type procEntry struct {
	pid, ppid, pgid, uid int
	start                uint64
	name                 string
	zombie               bool
}

// leftTarget is a process to end, with its group where it leads one that
// is all of the same data folder's.
type leftTarget struct {
	procEntry
	group bool
}

// leftIndexWriters is what to end of procs: the processes of account uid
// whose environment marks them as index writers of the data folder mark
// (IndexWriterEnv), and that name a server (ServerEnv: its pid and start)
// other than me that is not running now (running; a server that cannot be
// read counts as running). Where own, also those of this server that lost
// their parent (a pass killed before it ended its helpers). Never this
// server, what it runs under, or a zombie. A process is ended with its
// group where it leads the group and the group is not the server's
// (selfGroup); a process in a group led by another is ended alone.
func leftIndexWriters(procs []procEntry, env func(int) map[string]string, running func(string) bool, me, mark string, own bool, uid, self, selfGroup int) []leftTarget {
	if mark == "" {
		return nil
	}
	byPID := map[int]procEntry{}
	for _, p := range procs {
		byPID[p.pid] = p
	}
	mine := map[int]bool{}
	for pid := self; pid > 1 && !mine[pid]; pid = byPID[pid].ppid {
		mine[pid] = true
	}
	up := map[string]bool{}
	var out []leftTarget
	for _, p := range procs {
		if mine[p.pid] || p.zombie || p.uid != uid || p.pid <= 1 {
			continue
		}
		e := env(p.pid)
		id := e[ServerEnv]
		if e[IndexWriterEnv] != mark || id == "" {
			continue
		}
		if id == me {
			if !own || p.ppid != 1 {
				continue
			}
		} else {
			r, ok := up[id]
			if !ok {
				r = running(id)
				up[id] = r
			}
			if r {
				continue
			}
		}
		out = append(out, leftTarget{procEntry: p, group: p.pgid == p.pid && p.pgid != selfGroup})
	}
	// A process in a group another target leads goes with that group.
	led := map[int]bool{}
	for _, t := range out {
		if t.group {
			led[t.pid] = true
		}
	}
	return slices.DeleteFunc(out, func(t leftTarget) bool { return !t.group && led[t.pgid] })
}

// serverIDParts are id's pid and start ("<pid>.<start>"); ok false where
// id cannot be read.
func serverIDParts(id string) (pid int, start uint64, ok bool) {
	p, st, found := strings.Cut(id, ".")
	pid, err1 := strconv.Atoi(p)
	start, err2 := strconv.ParseUint(st, 10, 64)
	return pid, start, found && err1 == nil && err2 == nil && pid > 0
}

// leftSummary is the one log line's words: each program's name with how
// many of it were ended, no arguments or paths.
func leftSummary(ended []leftTarget) string {
	count := map[string]int{}
	var names []string
	for _, t := range ended {
		n := t.name
		if n == "" {
			n = "?"
		}
		if count[n] == 0 {
			names = append(names, n)
		}
		count[n]++
	}
	slices.Sort(names)
	parts := make([]string, len(names))
	for i, n := range names {
		parts[i] = n
		if count[n] > 1 {
			parts[i] += " ×" + strconv.Itoa(count[n])
		}
	}
	return strings.Join(parts, ", ")
}

// parseProcArgs reads macOS's kern.procargs2 for the environment: argc,
// the executable's path and its NUL padding, the arguments, then the
// environment, each ending in NUL.
func parseProcArgs(b []byte) map[string]string {
	if len(b) < 4 {
		return nil
	}
	argc := int(uint32(b[0]) | uint32(b[1])<<8 | uint32(b[2])<<16 | uint32(b[3])<<24)
	rest := b[4:]
	i := 0
	for i < len(rest) && rest[i] != 0 {
		i++
	}
	for i < len(rest) && rest[i] == 0 {
		i++
	}
	parts := strings.Split(string(rest[i:]), "\x00")
	if argc < 0 || len(parts) < argc {
		return nil
	}
	env := map[string]string{}
	for _, kv := range parts[argc:] {
		if kv == "" {
			break
		}
		if k, v, ok := strings.Cut(kv, "="); ok {
			env[k] = v
		}
	}
	return env
}
