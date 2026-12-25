package pwcode

import (
	"os"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// daemonStart is process pid's start, in /proc's count.
func daemonStart(pid int) (int64, bool) {
	start, err := processStart(pid)
	return start, err == nil
}

// pfExiting is the kernel's flag of a process that is ending (PF_EXITING).
const pfExiting = 0x4

// reapPatience is how long a daemon of the Studio's that is ending is
// waited for before it is left for a later try.
const reapPatience = time.Second

// waitIfOurZombie waits for process pid, started at start, where it is a
// child of this process that has ended. It reports whether that process is
// gone: waited for now, or no longer there (its pid another process's, or
// none).
//
// A process with several threads shows Z while its other threads are
// still ending, and cannot be waited for until they are gone; its socket
// may be dead before it shows Z at all. One of this process's that is
// ending is tried again, a few ms apart, for up to reapPatience. One that
// is not ending is never waited for.
func waitIfOurZombie(pid int, start int64) bool {
	for until := time.Now().Add(reapPatience); ; time.Sleep(5 * time.Millisecond) {
		state, ppid, flags, s, ok := procStat(pid)
		if !ok || s != start {
			return true
		}
		if ppid != os.Getpid() {
			return false
		}
		if state == "Z" {
			var ws syscall.WaitStatus
			got, err := syscall.Wait4(pid, &ws, syscall.WNOHANG, nil)
			if got == pid || err == syscall.ECHILD {
				return true
			}
		} else if flags&pfExiting == 0 {
			return false
		}
		if time.Now().After(until) {
			return false
		}
	}
}

// procStat is process pid's state, parent, flags and start, from
// /proc/<pid>/stat; ok is false where there is no such process.
func procStat(pid int) (state string, ppid int, flags uint64, start int64, ok bool) {
	b, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	if err != nil {
		return "", 0, 0, 0, false
	}
	s := string(b)
	i := strings.LastIndex(s, ") ")
	if i < 0 {
		return "", 0, 0, -1, true
	}
	// After the name: state (field 3), ppid, ..., flags (9), ..., and the
	// start (22), the 20th.
	f := strings.Fields(s[i+2:])
	if len(f) < 20 {
		return "", 0, 0, -1, true
	}
	ppid, _ = strconv.Atoi(f[1])
	flags, _ = strconv.ParseUint(f[6], 10, 64)
	start, _ = strconv.ParseInt(f[19], 10, 64)
	return f[0], ppid, flags, start, true
}
