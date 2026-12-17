package memlimit

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"log/slog"
	"os"
	"strings"
	"sync"
	"time"
	"unsafe"

	"golang.org/x/sys/unix"
)

// rusageInfoV0 is libproc's rusage_info_v0.
type rusageInfoV0 struct {
	UUID                                   [16]byte
	UserTime, SystemTime                   uint64
	PkgIdleWkups, InterruptWkups, Pageins  uint64
	WiredSize, ResidentSize, PhysFootprint uint64
	ProcStartAbstime, ProcExitAbstime      uint64
}

// footprint is process pid's own memory as macOS counts it for memory
// pressure (phys_footprint, what Activity Monitor shows as Memory): its
// dirty and compressed pages, not the pages of files it maps, which it
// shares with every other process mapping them.
func footprint(pid int) (uint64, bool) {
	var ri rusageInfoV0
	if procPidRusage(pid, 0, unsafe.Pointer(&ri)) != nil {
		return 0, false
	}
	return ri.PhysFootprint, true
}

// SelfRSS is the memory this process holds, 0 where it cannot be read.
func SelfRSS() uint64 {
	m, _ := footprint(os.Getpid())
	return m
}

// followed remembers each process found below a root, so one that leaves
// its parent for launchd, as a daemon does, is still counted below the
// root: macOS has no subreaper to keep it there.
var followed = struct {
	sync.Mutex
	m map[int]follow
}{m: map[int]follow{}}

type follow struct {
	start  unix.Timeval
	parent int
}

const zombieState = 5 // SZOMB

// Snapshot is the memory of process root itself and every process below
// it, each with its parent. A process that left a process below root for
// launchd stays below its old parent, or below root once that parent is
// gone.
func Snapshot(root int) (self uint64, below []Proc, ok bool) {
	ps, err := unix.SysctlKinfoProcSlice("kern.proc.all")
	if err != nil {
		return 0, nil, false
	}
	type st struct {
		ppid, pgid, uid int
		name            string
		zombie          bool
		start           unix.Timeval
	}
	all := make(map[int]st, len(ps))
	for i := range ps {
		p := &ps[i]
		name := p.Proc.P_comm[:]
		if j := bytes.IndexByte(name, 0); j >= 0 {
			name = name[:j]
		}
		all[int(p.Proc.P_pid)] = st{int(p.Eproc.Ppid), int(p.Eproc.Pgid), int(p.Eproc.Pcred.P_ruid), string(name), p.Proc.P_stat == zombieState, p.Proc.P_starttime}
	}
	followed.Lock()
	defer followed.Unlock()
	if r, there := all[root]; there {
		want := rootEnv + "=" + mark(root, r.start)
		me := os.Getuid()
		seen := map[string]bool{}
		for pid, s := range all {
			if s.ppid != 1 || s.uid != me || s.zombie {
				continue
			}
			if _, f := followed.m[pid]; f {
				continue
			}
			k := mark(pid, s.start)
			seen[k] = true
			v, ok := checked[k]
			if !ok {
				_, env := procArgs(pid)
				for _, e := range env {
					if strings.HasPrefix(e, rootEnv+"=") {
						v = e
					}
				}
				checked[k] = v
			}
			if v == want {
				followed.m[pid] = follow{s.start, root}
			}
		}
		for k := range checked {
			if !seen[k] {
				delete(checked, k)
			}
		}
	}
	for pid, f := range followed.m {
		s, live := all[pid]
		if !live || s.start != f.start {
			delete(followed.m, pid)
			continue
		}
		if s.ppid == 1 {
			if _, there := all[f.parent]; there {
				s.ppid = f.parent
			} else {
				s.ppid = root
			}
			all[pid] = s
		}
	}
	kids := map[int][]int{}
	for pid, s := range all {
		kids[s.ppid] = append(kids[s.ppid], pid)
	}
	self, _ = footprint(root)
	for queue := kids[root]; len(queue) > 0; {
		pid := queue[0]
		queue = append(queue[1:], kids[pid]...)
		s := all[pid]
		p := Proc{PID: pid, PPID: s.ppid, PGID: s.pgid, Name: s.name, Zombie: s.zombie, UID: s.uid}
		if !s.zombie {
			p.RSS, _ = footprint(pid)
		}
		below = append(below, p)
		followed.m[pid] = follow{s.start, s.ppid}
	}
	return self, below, true
}

// cmdline is process pid's arguments.
func cmdline(pid int) []string {
	args, _ := procArgs(pid)
	return args
}

// procArgs is process pid's arguments and environment (kern.procargs2:
// argc, the executable's path, padding, the arguments, then the
// environment), for a process of this account.
func procArgs(pid int) (args, env []string) {
	b, err := unix.SysctlRaw("kern.procargs2", pid)
	if err != nil || len(b) < 4 {
		return nil, nil
	}
	argc := int(binary.LittleEndian.Uint32(b))
	b = b[4:]
	i := bytes.IndexByte(b, 0)
	if i < 0 {
		return nil, nil
	}
	b = bytes.TrimLeft(b[i:], "\x00")
	for len(b) > 0 {
		j := bytes.IndexByte(b, 0)
		if j < 0 {
			j = len(b)
		}
		if j == 0 {
			break
		}
		if len(args) < argc {
			args = append(args, string(b[:j]))
		} else {
			env = append(env, string(b[:j]))
		}
		b = b[min(j+1, len(b)):]
	}
	return args, env
}

// rootEnv marks the environment of everything the governed server starts
// (adopt), which each process passes on to the processes it starts: a
// process launchd took over that carries the server's mark is the
// server's, though it left before Snapshot ever saw it.
const rootEnv = "STUDIO_MEMLIMIT_ROOT"

func mark(pid int, start unix.Timeval) string {
	return fmt.Sprintf("%d.%d.%d", pid, start.Sec, start.Usec)
}

// checked remembers, for each process launchd runs, whether it carries a
// server's mark, so its environment is read once.
var checked = map[string]string{}

// adopt marks the environment the server's programs inherit (rootEnv),
// so Snapshot finds a process that left its parent for launchd. An
// account can set no hard line on a tree of processes on macOS.
func adopt(ctx context.Context, limit uint64, log *slog.Logger) bool {
	if p, err := unix.SysctlKinfoProc("kern.proc.pid", os.Getpid()); err == nil {
		os.Setenv(rootEnv, mark(os.Getpid(), p.Proc.P_starttime))
	}
	return false
}

func owner() int { return os.Getuid() }

func physical() uint64 { return Total() }

// available is the memory macOS reports free for programs, as the share
// of it memorystatus watches (kern.memorystatus_level).
func available() (uint64, bool) {
	lvl, err := unix.SysctlUint32("kern.memorystatus_level")
	if err != nil || lvl == 0 {
		return 0, false
	}
	return Total() / 100 * uint64(lvl), true
}

// tender has nothing to wait for on macOS: launchd waits for what leaves.
func tender() func(int, []Proc, map[int]bool) { return func(int, []Proc, map[int]bool) {} }

// FollowParent ends this program when the server that started it does:
// macOS has no parent-death signal, so it watches for launchd taking it
// over.
func FollowParent() {
	parent := os.Getppid()
	go func() {
		for range time.Tick(time.Second) {
			if os.Getppid() != parent {
				os.Exit(3)
			}
		}
	}()
}

// retune has no hard line to move on macOS.
func retune(limit, server uint64) {}

// nudge never fires here: the Governor looks on its own clock.
var nudge chan struct{}
