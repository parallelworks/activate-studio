//go:build windows

package pikoinstall

import (
	"errors"
	"os"
	"time"

	"golang.org/x/sys/windows"
)

// lockList takes the lock piko's commands take on its list (gofrs/flock:
// LockFileEx, exclusive, on byte 0 for one byte of the list's ".lock"
// file), waiting up to wait for a piko command that holds it. unlock lets
// it go.
func lockList(p string, wait time.Duration) (unlock func(), err error) {
	f, err := os.OpenFile(p, os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return nil, err
	}
	h := windows.Handle(f.Fd())
	end := time.Now().Add(wait)
	for {
		err = windows.LockFileEx(h, windows.LOCKFILE_EXCLUSIVE_LOCK|windows.LOCKFILE_FAIL_IMMEDIATELY, 0, 1, 0, &windows.Overlapped{})
		if err == nil {
			return func() { _ = windows.UnlockFileEx(h, 0, 1, 0, &windows.Overlapped{}); f.Close() }, nil
		}
		busy := errors.Is(err, windows.ERROR_LOCK_VIOLATION) || errors.Is(err, windows.ERROR_IO_PENDING)
		if !busy || time.Now().After(end) {
			f.Close()
			if busy {
				return nil, errors.New("its lock was held for longer than " + wait.String())
			}
			return nil, err
		}
		time.Sleep(50 * time.Millisecond)
	}
}
