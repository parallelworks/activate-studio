//go:build linux

package pwcode

import (
	"errors"
	"net"
	"os"
	"strconv"
	"strings"

	"golang.org/x/sys/unix"
)

// socketPeer is the pid and uid of the process at the other end of the
// unix socket c, as the kernel says (SO_PEERCRED).
func socketPeer(c net.Conn) (pid, uid int, err error) {
	uc, ok := c.(*net.UnixConn)
	if !ok {
		return 0, 0, errors.New("not a unix socket")
	}
	raw, err := uc.SyscallConn()
	if err != nil {
		return 0, 0, err
	}
	var cred *unix.Ucred
	var gerr error
	if err := raw.Control(func(fd uintptr) { cred, gerr = unix.GetsockoptUcred(int(fd), unix.SOL_SOCKET, unix.SO_PEERCRED) }); err != nil {
		return 0, 0, err
	}
	if gerr != nil {
		return 0, 0, gerr
	}
	return int(cred.Pid), int(cred.Uid), nil
}

// userHZ is the clock tick /proc counts in (USER_HZ, 100 on Linux).
const userHZ = 100

// processStart is when process pid started, in clock ticks since boot
// (/proc/<pid>/stat field 22): with its pid, it names one process, never
// another that has its pid again.
func processStart(pid int) (int64, error) {
	b, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	if err != nil {
		return 0, err
	}
	s := string(b)
	i := strings.LastIndex(s, ") ")
	if i < 0 {
		return 0, errors.New("its stat could not be read")
	}
	// After the name, field 3 is first: field 22 is the 20th.
	fields := strings.Fields(s[i+2:])
	if len(fields) < 20 {
		return 0, errors.New("its stat could not be read")
	}
	return strconv.ParseInt(fields[19], 10, 64)
}

// startClock is now, in processStart's count.
func startClock() (int64, error) {
	var ts unix.Timespec
	if err := unix.ClockGettime(unix.CLOCK_BOOTTIME, &ts); err != nil {
		return 0, err
	}
	return ts.Nano() / (1e9 / userHZ), nil
}

// bootID names this boot of the system (/proc/sys/kernel/random/boot_id):
// a pid and start kept across a Studio restart are of this boot only.
func bootID() (string, error) {
	b, err := os.ReadFile("/proc/sys/kernel/random/boot_id")
	if err != nil {
		return "", err
	}
	id := strings.TrimSpace(string(b))
	if id == "" {
		return "", errors.New("no boot id")
	}
	return id, nil
}
