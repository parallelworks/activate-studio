//go:build !linux && !windows

package libapi

import (
	"errors"

	"golang.org/x/sys/unix"
)

// studioRuns says whether pid runs. Its program is not told here, so a
// process that has the pid since counts as a Studio.
func studioRuns(pid int) bool {
	err := unix.Kill(pid, 0)
	return err == nil || errors.Is(err, unix.EPERM)
}
