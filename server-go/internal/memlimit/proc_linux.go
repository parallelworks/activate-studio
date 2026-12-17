package memlimit

import (
	"bufio"
	"bytes"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

var pageSize = uint64(os.Getpagesize())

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
	b, err := os.ReadFile("/proc/sys/vm/min_free_kbytes")
	if err != nil {
		return 0
	}
	n, _ := strconv.ParseUint(strings.TrimSpace(string(b)), 10, 64)
	return n << 10
}

func meminfo(key string) uint64 {
	f, err := os.Open("/proc/meminfo")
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

// cgroupLimit is this process's control group's memory limit, 0 for none.
func cgroupLimit() uint64 {
	b, err := os.ReadFile("/proc/self/cgroup")
	if err != nil {
		return 0
	}
	var best uint64
	for _, line := range strings.Split(strings.TrimSpace(string(b)), "\n") {
		parts := strings.SplitN(line, ":", 3)
		if len(parts) != 3 {
			continue
		}
		var files []string
		switch {
		case parts[0] == "0" && parts[1] == "": // v2
			for dir := parts[2]; ; dir = filepath.Dir(dir) {
				files = append(files, filepath.Join("/sys/fs/cgroup", dir, "memory.max"))
				if dir == "/" || dir == "." {
					break
				}
			}
		case strings.Contains(parts[1], "memory"): // v1
			files = append(files, filepath.Join("/sys/fs/cgroup/memory", parts[2], "memory.limit_in_bytes"))
		}
		for _, f := range files {
			raw, err := os.ReadFile(f)
			if err != nil {
				continue
			}
			n, err := strconv.ParseUint(strings.TrimSpace(string(raw)), 10, 64)
			// v1 says "no limit" with a huge number.
			if err == nil && n > 0 && n < 1<<62 && (best == 0 || n < best) {
				best = n
			}
		}
	}
	return best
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
	b, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/status")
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

// Snapshot is the memory of process root itself and every process below
// it, each with its parent.
func Snapshot(root int) (self uint64, below []Proc, ok bool) {
	ents, err := os.ReadDir("/proc")
	if err != nil {
		return 0, nil, false
	}
	type st struct {
		ppid, pgid int
		name       string
		zombie     bool
	}
	all := map[int]st{}
	for _, e := range ents {
		pid, err := strconv.Atoi(e.Name())
		if err != nil {
			continue
		}
		b, err := os.ReadFile("/proc/" + e.Name() + "/stat")
		if err != nil {
			continue
		}
		// pid (comm) state ppid pgrp ...; comm may hold spaces and parens.
		i := bytes.LastIndexByte(b, ')')
		j := bytes.IndexByte(b, '(')
		if i < 0 || j < 0 || j > i {
			continue
		}
		f := bytes.Fields(b[i+1:])
		if len(f) < 3 {
			continue
		}
		ppid, _ := strconv.Atoi(string(f[1]))
		pgid, _ := strconv.Atoi(string(f[2]))
		all[pid] = st{ppid, pgid, string(b[j+1 : i]), string(f[0]) == "Z"}
	}
	kids := map[int][]int{}
	for pid, s := range all {
		kids[s.ppid] = append(kids[s.ppid], pid)
	}
	self, _, _ = status(root)
	for queue := kids[root]; len(queue) > 0; {
		pid := queue[0]
		queue = append(queue[1:], kids[pid]...)
		s := all[pid]
		p := Proc{PID: pid, PPID: s.ppid, PGID: s.pgid, Name: s.name, Zombie: s.zombie, UID: -1}
		if !s.zombie {
			p.RSS, p.UID, _ = status(pid)
		}
		below = append(below, p)
	}
	return self, below, true
}

// cmdline is process pid's arguments.
func cmdline(pid int) []string {
	b, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/cmdline")
	if err != nil {
		return nil
	}
	return strings.Split(strings.TrimRight(string(b), "\x00"), "\x00")
}
