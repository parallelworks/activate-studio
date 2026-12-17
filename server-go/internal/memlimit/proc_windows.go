package memlimit

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	psapi                    = windows.NewLazySystemDLL("psapi.dll")
	procGetProcessMemoryInfo = psapi.NewProc("GetProcessMemoryInfo")
	kernel32                 = windows.NewLazySystemDLL("kernel32.dll")
	procGlobalMemoryStatusEx = kernel32.NewProc("GlobalMemoryStatusEx")
)

// processMemoryCountersEx is psapi's PROCESS_MEMORY_COUNTERS_EX.
type processMemoryCountersEx struct {
	CB                         uint32
	PageFaultCount             uint32
	PeakWorkingSetSize         uintptr
	WorkingSetSize             uintptr
	QuotaPeakPagedPoolUsage    uintptr
	QuotaPagedPoolUsage        uintptr
	QuotaPeakNonPagedPoolUsage uintptr
	QuotaNonPagedPoolUsage     uintptr
	PagefileUsage              uintptr
	PeakPagefileUsage          uintptr
	PrivateUsage               uintptr
}

// memoryStatusEx is kernel32's MEMORYSTATUSEX.
type memoryStatusEx struct {
	Length                                      uint32
	MemoryLoad                                  uint32
	TotalPhys, AvailPhys                        uint64
	TotalPageFile, AvailPageFile                uint64
	TotalVirtual, AvailVirtual, AvailExtVirtual uint64
}

func memoryStatus() (memoryStatusEx, bool) {
	m := memoryStatusEx{Length: uint32(unsafe.Sizeof(memoryStatusEx{}))}
	r, _, _ := procGlobalMemoryStatusEx.Call(uintptr(unsafe.Pointer(&m)))
	return m, r != 0
}

// Total is the computer's memory.
func Total() uint64 {
	m, ok := memoryStatus()
	if !ok {
		return 0
	}
	return m.TotalPhys
}

func bounded() bool { return false }

func physical() uint64 { return Total() }

func available() (uint64, bool) {
	m, ok := memoryStatus()
	return m.AvailPhys, ok && m.AvailPhys > 0
}

// private is process h's own memory: the memory it has committed
// (PrivateUsage), which is what a job's memory limit counts, not the
// pages of files it maps.
func private(h windows.Handle) (uint64, bool) {
	c := processMemoryCountersEx{CB: uint32(unsafe.Sizeof(processMemoryCountersEx{}))}
	r, _, _ := procGetProcessMemoryInfo.Call(uintptr(h), uintptr(unsafe.Pointer(&c)), uintptr(c.CB))
	return uint64(c.PrivateUsage), r != 0
}

// created is when process h started, 0 when it cannot be read.
func created(h windows.Handle) int64 {
	var c, e, k, u windows.Filetime
	if windows.GetProcessTimes(h, &c, &e, &k, &u) != nil {
		return 0
	}
	return c.Nanoseconds()
}

// SelfRSS is the memory this process holds, 0 where it cannot be read.
func SelfRSS() uint64 {
	m, _ := private(windows.CurrentProcess())
	return m
}

// notOurs marks a process the Studio may not read or stop (another
// account's, or a protected one): owner never matches it.
const notOurs = -2

func owner() int { return -1 }

// jobMembers lists the processes in the Studio's job (adopt), nil when
// there is none: these are the server's whatever their parent, as a
// process that outlives its parent keeps its job.
var jobMembers func() map[int]bool

var names = struct {
	sync.Mutex
	m map[int]string
}{m: map[int]string{}}

// Snapshot is the memory of process root itself and every process below
// it, each with its parent. Windows does not move a process whose parent
// exits, and gives the parent's id to new processes, so a process counts
// as a child only if it started after its parent; a process in the
// Studio's job that no longer has a parent below root counts below root.
func Snapshot(root int) (self uint64, below []Proc, ok bool) {
	snap, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return 0, nil, false
	}
	defer windows.CloseHandle(snap)
	type st struct {
		ppid int
		name string
	}
	all := map[int]st{}
	var e windows.ProcessEntry32
	e.Size = uint32(unsafe.Sizeof(e))
	for err = windows.Process32First(snap, &e); err == nil; err = windows.Process32Next(snap, &e) {
		all[int(e.ProcessID)] = st{int(e.ParentProcessID), windows.UTF16ToString(e.ExeFile[:])}
	}
	opened := map[int]windows.Handle{}
	defer func() {
		for _, h := range opened {
			windows.CloseHandle(h)
		}
	}()
	open := func(pid int) windows.Handle {
		if h, ok := opened[pid]; ok {
			return h
		}
		h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
		if err != nil {
			h = 0
		}
		opened[pid] = h
		return h
	}
	var members map[int]bool
	if jobMembers != nil {
		members = jobMembers()
	}
	kids := map[int][]int{}
	for pid, s := range all {
		if pid == root || pid == 0 {
			continue
		}
		parent := s.ppid
		if members[pid] && (all[parent] == st{} || !members[parent] && parent != root) {
			parent = root
		}
		kids[parent] = append(kids[parent], pid)
	}
	rh := open(root)
	self, _ = private(rh)
	seen := map[int]bool{root: true}
	for queue := kids[root]; len(queue) > 0; {
		pid := queue[0]
		queue = queue[1:]
		if seen[pid] {
			continue
		}
		s := all[pid]
		h := open(pid)
		parentHandle := open(s.ppid)
		// A process whose recorded parent started after it is another's
		// child, given a recycled id.
		if !members[pid] && h != 0 && parentHandle != 0 && created(h) < created(parentHandle) {
			continue
		}
		seen[pid] = true
		p := Proc{PID: pid, PPID: s.ppid, Name: s.name, UID: -1}
		if members[pid] && !seen[s.ppid] {
			p.PPID = root
		}
		if h == 0 {
			p.UID = notOurs
		} else {
			p.RSS, _ = private(h)
		}
		below = append(below, p)
		queue = append(queue, kids[pid]...)
	}
	names.Lock()
	for _, p := range below {
		names.m[p.PID] = p.Name
	}
	names.Unlock()
	return self, below, true
}

// cmdline is the program process pid runs, without its arguments, which
// Windows keeps in the process's own memory: enough for classOf, as the
// server marks its indexing programs when it starts them.
func cmdline(pid int) []string {
	names.Lock()
	n := names.m[pid]
	names.Unlock()
	if n == "" {
		return nil
	}
	return []string{strings.TrimSuffix(filepath.Base(n), ".exe")}
}

// FollowParent ends this program when the server that started it does:
// Windows has no parent-death signal and never gives the program a new
// parent, so it waits on its parent's handle.
func FollowParent() {
	h, err := windows.OpenProcess(windows.SYNCHRONIZE|windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(os.Getppid()))
	if err != nil {
		return
	}
	// The id may already belong to another process.
	if created(h) > created(windows.CurrentProcess()) {
		windows.CloseHandle(h)
		return
	}
	go func() {
		windows.WaitForSingleObject(h, windows.INFINITE)
		os.Exit(3)
	}()
}
