package speakrail

import (
	"syscall"

	"golang.org/x/sys/unix"
)

// memory is the computer's memory, in bytes.
func memory() int64 {
	n, err := unix.SysctlUint64("hw.memsize")
	if err != nil {
		return 0
	}
	return int64(n)
}

// parentDeath has no counterpart on macOS: what a Studio that died left
// running is stopped when the next one starts (Manager.sweep).
func parentDeath(*syscall.SysProcAttr) {}
