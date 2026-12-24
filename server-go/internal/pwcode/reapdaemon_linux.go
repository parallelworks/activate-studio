package pwcode

import (
	"os"
	"strconv"
	"strings"
	"syscall"
)

// daemonStart is process pid's start, in /proc's count.
func daemonStart(pid int) (int64, bool) {
	start, err := processStart(pid)
	return start, err == nil
}

// waitIfOurZombie waits for process pid, started at start, where it is a
// zombie child of this process. It reports whether that process is gone:
// waited for now, or no longer there (its pid another process's, or none).
func waitIfOurZombie(pid int, start int64) bool {
	b, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	if err != nil {
		return true
	}
	s := string(b)
	i := strings.LastIndex(s, ") ")
	if i < 0 {
		return false
	}
	// After the name: state, ppid, ... and the start, field 22, the 20th.
	f := strings.Fields(s[i+2:])
	if len(f) < 20 {
		return false
	}
	if f[19] != strconv.FormatInt(start, 10) {
		return true
	}
	if f[0] != "Z" || f[1] != strconv.Itoa(os.Getpid()) {
		return false
	}
	var ws syscall.WaitStatus
	got, err := syscall.Wait4(pid, &ws, syscall.WNOHANG, nil)
	return got == pid || err == syscall.ECHILD
}
