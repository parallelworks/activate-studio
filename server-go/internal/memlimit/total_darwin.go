package memlimit

import "golang.org/x/sys/unix"

// Total is the Mac's memory.
func Total() uint64 {
	n, err := unix.SysctlUint64("hw.memsize")
	if err != nil {
		return 0
	}
	return n
}

func bounded() bool { return false }
