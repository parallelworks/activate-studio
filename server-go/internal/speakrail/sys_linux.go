package speakrail

import (
	"syscall"

	"golang.org/x/sys/unix"
)

// memory is the computer's memory, in bytes.
func memory() int64 {
	var si unix.Sysinfo_t
	if unix.Sysinfo(&si) != nil {
		return 0
	}
	return int64(si.Totalram) * int64(si.Unit)
}

// parentDeath has the kernel stop the program if the Studio dies first.
func parentDeath(a *syscall.SysProcAttr) { a.Pdeathsig = syscall.SIGTERM }
