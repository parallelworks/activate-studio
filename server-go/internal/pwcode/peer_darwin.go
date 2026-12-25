//go:build darwin

package pwcode

import (
	"errors"
	"fmt"
	"net"
	"time"

	"golang.org/x/sys/unix"
)

// socketPeer is the pid and uid of the process at the other end of the
// unix socket c, as the kernel says (LOCAL_PEERPID, LOCAL_PEERCRED).
func socketPeer(c net.Conn) (pid, uid int, err error) {
	uc, ok := c.(*net.UnixConn)
	if !ok {
		return 0, 0, errors.New("not a unix socket")
	}
	raw, err := uc.SyscallConn()
	if err != nil {
		return 0, 0, err
	}
	var cred *unix.Xucred
	var perr, cerr error
	if err := raw.Control(func(fd uintptr) {
		pid, perr = unix.GetsockoptInt(int(fd), unix.SOL_LOCAL, unix.LOCAL_PEERPID)
		cred, cerr = unix.GetsockoptXucred(int(fd), unix.SOL_LOCAL, unix.LOCAL_PEERCRED)
	}); err != nil {
		return 0, 0, err
	}
	if perr != nil {
		return 0, 0, perr
	}
	if cerr != nil {
		return 0, 0, cerr
	}
	return pid, int(cred.Uid), nil
}

// processStart is when process pid started, in microseconds since 1970:
// with its pid, it names one process, never another that has its pid
// again.
func processStart(pid int) (int64, error) {
	k, err := unix.SysctlKinfoProc("kern.proc.pid", pid)
	if err != nil {
		return 0, err
	}
	if int(k.Proc.P_pid) != pid {
		return 0, errors.New("no such process")
	}
	t := k.Proc.P_starttime
	return int64(t.Sec)*1e6 + int64(t.Usec), nil
}

// startClock is now, in processStart's count.
func startClock() (int64, error) { return time.Now().UnixMicro(), nil }

// bootID names this boot of the system (kern.boottime): a pid and start
// kept across a Studio restart are of this boot only.
func bootID() (string, error) {
	tv, err := unix.SysctlTimeval("kern.boottime")
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%d.%06d", tv.Sec, tv.Usec), nil
}
