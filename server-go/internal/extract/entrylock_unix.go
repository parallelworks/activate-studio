//go:build linux || darwin || freebsd || netbsd || openbsd || dragonfly

package extract

import (
	"errors"
	"os"

	"golang.org/x/sys/unix"
)

var errEntriesHeld = errors.New("the entries are being written")

// lockEntries locks f, alone or shared, waiting or not (errEntriesHeld).
func lockEntries(f *os.File, alone, wait bool) error {
	how := unix.LOCK_SH
	if alone {
		how = unix.LOCK_EX
	}
	if !wait {
		how |= unix.LOCK_NB
	}
	for {
		err := unix.Flock(int(f.Fd()), how)
		switch {
		case errors.Is(err, unix.EINTR):
			continue
		case errors.Is(err, unix.EWOULDBLOCK):
			return errEntriesHeld
		}
		return err
	}
}

func unlockEntries(f *os.File) { unix.Flock(int(f.Fd()), unix.LOCK_UN) }
