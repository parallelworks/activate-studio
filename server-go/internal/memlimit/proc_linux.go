package memlimit

import (
	"bufio"
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

// procRoot and cgroupRoot are where the kernel's process table and
// control groups are read: tests point them at trees of their own.
var (
	procRoot   = "/proc"
	cgroupRoot = "/sys/fs/cgroup"
)

// Total is the memory this process may use: the computer's, less what the
// kernel keeps free for itself (vm.min_free_kbytes: 4 GiB on the hardened
// images clusters' nodes are built from, a few MiB elsewhere), or its
// control group's limit where that is less (a container, a job's
// allocation).
func Total() uint64 {
	total := meminfo("MemTotal:")
	if r := minFree(); r < total/2 {
		total -= r
	}
	if c := cgroupLimit(); c > 0 && (total == 0 || c < total) {
		total = c
	}
	return total
}

func minFree() uint64 {
	b, err := os.ReadFile(procRoot + "/sys/vm/min_free_kbytes")
	if err != nil {
		return 0
	}
	n, _ := strconv.ParseUint(strings.TrimSpace(string(b)), 10, 64)
	return n << 10
}

func meminfo(key string) uint64 {
	f, err := os.Open(procRoot + "/meminfo")
	if err != nil {
		return 0
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		if v, ok := strings.CutPrefix(sc.Text(), key); ok {
			n, _ := strconv.ParseUint(strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(v), "kB")), 10, 64)
			return n << 10
		}
	}
	return 0
}

func bounded() bool { return cgroupLimit() > 0 }

// available is the memory left to take without reclaiming, and the floor
// under which that is too little: in a bounded v2 group (a container, a
// job), the group's own, as the computer's counts everyone else's; the
// computer's otherwise, or when less.
func available() (avail, low uint64) {
	avail = meminfo("MemAvailable:")
	low = max(512<<20, meminfo("MemTotal:")*3/100)
	g := boundingGroup()
	if g == "" {
		return avail, low
	}
	limit, used := readUint(filepath.Join(g, "memory.max")), readUint(filepath.Join(g, "memory.current"))
	if limit == 0 || used == 0 {
		return avail, low
	}
	// Cached file pages the group can drop count as free, as in
	// MemAvailable.
	free := statValue(filepath.Join(g, "memory.stat"), "inactive_file")
	if used < limit {
		free += limit - used
	}
	if free < avail {
		return free, max(min(512<<20, limit/8), limit*3/100)
	}
	return avail, low
}

// cgroupLimit is this process's control group's memory limit, 0 for none:
// the least of the limits on its group and every group above it.
func cgroupLimit() uint64 {
	b, err := os.ReadFile(procRoot + "/self/cgroup")
	if err != nil {
		return 0
	}
	var best uint64
	take := func(n uint64) {
		// v1 says "no limit" with a huge number, v2 with "max".
		if n > 0 && n < 1<<62 && (best == 0 || n < best) {
			best = n
		}
	}
	for _, line := range strings.Split(strings.TrimSpace(string(b)), "\n") {
		parts := strings.SplitN(line, ":", 3)
		if len(parts) != 3 {
			continue
		}
		switch {
		case parts[0] == "0" && parts[1] == "": // v2
			for dir := parts[2]; ; dir = filepath.Dir(dir) {
				take(readUint(filepath.Join(cgroupRoot, dir, "memory.max")))
				if dir == "/" || dir == "." {
					break
				}
			}
		case slices.Contains(strings.Split(parts[1], ","), "memory"): // v1
			// A scheduler sets the limit on the job's group, above the
			// task's; v1 gives the least of them as
			// hierarchical_memory_limit. Inside a container with no group
			// namespace the host's path is not there, and the container's
			// own group is the mount's root.
			for _, dir := range []string{filepath.Join(cgroupRoot, "memory", parts[2]), filepath.Join(cgroupRoot, "memory")} {
				take(readUint(filepath.Join(dir, "memory.limit_in_bytes")))
				take(statValue(filepath.Join(dir, "memory.stat"), "hierarchical_memory_limit"))
			}
		}
	}
	return best
}

func readUint(f string) uint64 {
	raw, err := os.ReadFile(f)
	if err != nil {
		return 0
	}
	n, _ := strconv.ParseUint(strings.TrimSpace(string(raw)), 10, 64)
	return n
}

func statValue(f, key string) uint64 {
	raw, err := os.ReadFile(f)
	if err != nil {
		return 0
	}
	for _, line := range strings.Split(string(raw), "\n") {
		if v, ok := strings.CutPrefix(line, key+" "); ok {
			n, _ := strconv.ParseUint(strings.TrimSpace(v), 10, 64)
			return n
		}
	}
	return 0
}

// SelfRSS is the memory this process holds, 0 where it cannot be read.
func SelfRSS() uint64 {
	m, _, _ := status(os.Getpid())
	return m
}

// status is process pid's own memory: its anonymous and shared memory
// (RssAnon and RssShmem), not the pages of files it maps, which it shares
// with every other process mapping them (the studio-server binary each
// child runs, a model, a database) and the kernel can drop. It also says
// whose the process is.
func status(pid int) (mem uint64, uid int, ok bool) {
	b, err := os.ReadFile(procRoot + "/" + strconv.Itoa(pid) + "/status")
	if err != nil {
		return 0, -1, false
	}
	uid = -1
	for _, line := range bytes.Split(b, []byte("\n")) {
		k, v, found := bytes.Cut(line, []byte(":"))
		if !found {
			continue
		}
		switch string(k) {
		case "RssAnon", "RssShmem":
			f := bytes.Fields(v)
			if len(f) > 0 {
				n, _ := strconv.ParseUint(string(f[0]), 10, 64)
				mem += n << 10
			}
		case "Uid":
			f := bytes.Fields(v)
			if len(f) > 0 {
				uid, _ = strconv.Atoi(string(f[0]))
			}
		}
	}
	return mem, uid, true
}

// stat is one process's line in /proc/<pid>/stat.
type stat struct {
	ppid, pgid int
	name       string
	zombie     bool
	start      uint64
}

func readStat(pid int) (stat, bool) {
	b, err := os.ReadFile(procRoot + "/" + strconv.Itoa(pid) + "/stat")
	if err != nil {
		return stat{}, false
	}
	// pid (comm) state ppid pgrp ... starttime (22nd); comm may hold
	// spaces and parens.
	i := bytes.LastIndexByte(b, ')')
	j := bytes.IndexByte(b, '(')
	if i < 0 || j < 0 || j > i {
		return stat{}, false
	}
	f := bytes.Fields(b[i+1:])
	if len(f) < 20 {
		return stat{}, false
	}
	ppid, _ := strconv.Atoi(string(f[1]))
	pgid, _ := strconv.Atoi(string(f[2]))
	start, _ := strconv.ParseUint(string(f[19]), 10, 64)
	return stat{ppid, pgid, string(b[j+1 : i]), string(f[0]) == "Z", start}, true
}

// procStart is process pid's start time, 0 where it cannot be read.
func procStart(pid int) uint64 {
	s, _ := readStat(pid)
	return s.start
}

// children is the processes whose parent is pid, from the kernel's own
// list of each of its threads' children: reading them costs as many files
// as the Studio has processes, not as many as the computer has. ok is
// false where the kernel keeps no such list.
func children(pid int) (kids []int, ok bool) {
	tasks, err := os.ReadDir(procRoot + "/" + strconv.Itoa(pid) + "/task")
	if err != nil {
		return nil, false
	}
	for _, t := range tasks {
		b, err := os.ReadFile(procRoot + "/" + strconv.Itoa(pid) + "/task/" + t.Name() + "/children")
		if err != nil {
			return nil, false
		}
		for _, f := range strings.Fields(string(b)) {
			if n, err := strconv.Atoi(f); err == nil {
				kids = append(kids, n)
			}
		}
	}
	return kids, true
}

// Snapshot is the memory of process root itself and every process below
// it, each with its parent.
func Snapshot(root int) (self uint64, below []Proc, ok bool) {
	if _, ok := children(root); !ok {
		return snapshotAll(root)
	}
	self, _, _ = status(root)
	for queue, _ := children(root); len(queue) > 0; {
		pid := queue[0]
		queue = queue[1:]
		s, ok := readStat(pid)
		if !ok {
			continue
		}
		below = append(below, proc(pid, s))
		if kids, ok := children(pid); ok {
			queue = append(queue, kids...)
		}
	}
	return self, below, true
}

func proc(pid int, s stat) Proc {
	p := Proc{PID: pid, PPID: s.ppid, PGID: s.pgid, Name: s.name, Zombie: s.zombie, UID: -1, Start: s.start}
	if !s.zombie {
		p.RSS, p.UID, _ = status(pid)
	}
	return p
}

// all is every process the computer runs.
func all() map[int]stat {
	ents, err := os.ReadDir(procRoot)
	if err != nil {
		return nil
	}
	out := map[int]stat{}
	for _, e := range ents {
		pid, err := strconv.Atoi(e.Name())
		if err != nil {
			continue
		}
		if s, ok := readStat(pid); ok {
			out[pid] = s
		}
	}
	return out
}

// snapshotAll is Snapshot from the whole process table, where the kernel
// keeps no list of children.
func snapshotAll(root int) (self uint64, below []Proc, ok bool) {
	every := all()
	if every == nil {
		return 0, nil, false
	}
	kids := map[int][]int{}
	for pid, s := range every {
		kids[s.ppid] = append(kids[s.ppid], pid)
	}
	self, _, _ = status(root)
	for queue := kids[root]; len(queue) > 0; {
		pid := queue[0]
		queue = append(queue[1:], kids[pid]...)
		below = append(below, proc(pid, every[pid]))
	}
	return self, below, true
}

// environ is process pid's environment, nil where it cannot be read (it
// is another account's).
func environ(pid int) map[string]string {
	b, err := os.ReadFile(procRoot + "/" + strconv.Itoa(pid) + "/environ")
	if err != nil {
		return nil
	}
	out := map[string]string{}
	for _, kv := range strings.Split(string(b), "\x00") {
		if k, v, ok := strings.Cut(kv, "="); ok {
			out[k] = v
		}
	}
	return out
}

// pressure is the share of the last ten seconds in which some process
// waited on memory (the kernel's pressure stall information), -1 where
// the kernel does not say. A computer about to stall says so here before
// its free memory runs out.
func pressure() float64 {
	// Inside a bounded group (a container, a job) the group's own: the
	// computer's counts everyone else's stalls too.
	if f := boundingGroup(); f != "" {
		if v := readPressure(filepath.Join(f, "memory.pressure")); v >= 0 {
			return v
		}
	}
	return readPressure(procRoot + "/pressure/memory")
}

// boundingGroup is the v2 control group directory, this process's or one
// above it, that sets a memory limit; "" for none or v1.
func boundingGroup() string {
	b, err := os.ReadFile(procRoot + "/self/cgroup")
	if err != nil {
		return ""
	}
	for _, line := range strings.Split(strings.TrimSpace(string(b)), "\n") {
		dir, ok := strings.CutPrefix(line, "0::")
		if !ok {
			continue
		}
		for ; ; dir = filepath.Dir(dir) {
			if n := readUint(filepath.Join(cgroupRoot, dir, "memory.max")); n > 0 && n < 1<<62 {
				return filepath.Join(cgroupRoot, dir)
			}
			if dir == "/" || dir == "." {
				return ""
			}
		}
	}
	return ""
}

// readPressure is the share of the last 10 s some process waited on
// memory, from a PSI file, -1 where it cannot be read.
func readPressure(f string) float64 {
	b, err := os.ReadFile(f)
	if err != nil {
		return -1
	}
	for _, line := range strings.Split(string(b), "\n") {
		if !strings.HasPrefix(line, "some ") {
			continue
		}
		for _, f := range strings.Fields(line) {
			if v, ok := strings.CutPrefix(f, "avg10="); ok {
				n, err := strconv.ParseFloat(v, 64)
				if err == nil {
					return n
				}
			}
		}
	}
	return -1
}

// cmdline is process pid's arguments.
func cmdline(pid int) []string {
	b, err := os.ReadFile(procRoot + "/" + strconv.Itoa(pid) + "/cmdline")
	if err != nil {
		return nil
	}
	return strings.Split(strings.TrimRight(string(b), "\x00"), "\x00")
}
