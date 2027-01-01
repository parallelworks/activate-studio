//go:build windows

package extdb

import (
	"errors"
	"os"

	"golang.org/x/sys/windows"
)

// openLockFile opens the lock file, made where it is not there: to write
// who holds it where this account may, else to read.
func openLockFile(p string) (*os.File, bool, error) {
	f, err := os.OpenFile(p, os.O_RDWR|os.O_CREATE, 0o664)
	if err == nil {
		return f, true, nil
	}
	if !errors.Is(err, os.ErrPermission) {
		return nil, false, err
	}
	f, rerr := os.OpenFile(p, os.O_RDONLY, 0)
	if rerr != nil {
		return nil, false, err
	}
	return f, false, nil
}

// lockUnsupported says err is a file system's that takes no locks.
func lockUnsupported(err error) bool {
	return errors.Is(err, windows.ERROR_NOT_SUPPORTED) || errors.Is(err, windows.ERROR_INVALID_FUNCTION)
}

// tryLock takes f's lock, not waited for: held false where another has it.
// A byte far past what the file says is locked, so that it can be read.
// The lock ends with the process.
func tryLock(f *os.File) (bool, error) {
	ol := windows.Overlapped{Offset: 0, OffsetHigh: 1}
	err := windows.LockFileEx(windows.Handle(f.Fd()), windows.LOCKFILE_EXCLUSIVE_LOCK|windows.LOCKFILE_FAIL_IMMEDIATELY, 0, 1, 0, &ol)
	if errors.Is(err, windows.ERROR_LOCK_VIOLATION) || errors.Is(err, windows.ERROR_IO_PENDING) {
		return false, nil
	}
	return err == nil, err
}
