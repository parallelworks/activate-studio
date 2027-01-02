package extract

import (
	"errors"
	"os"

	"golang.org/x/sys/windows"
)

var errEntriesHeld = errors.New("the entries are being written")

// lockEntries locks f, alone or shared, waiting or not (errEntriesHeld).
func lockEntries(f *os.File, alone, wait bool) error {
	var how uint32
	if alone {
		how |= windows.LOCKFILE_EXCLUSIVE_LOCK
	}
	if !wait {
		how |= windows.LOCKFILE_FAIL_IMMEDIATELY
	}
	ol := windows.Overlapped{}
	err := windows.LockFileEx(windows.Handle(f.Fd()), how, 0, 1, 0, &ol)
	if errors.Is(err, windows.ERROR_LOCK_VIOLATION) || errors.Is(err, windows.ERROR_IO_PENDING) {
		return errEntriesHeld
	}
	return err
}

func unlockEntries(f *os.File) {
	ol := windows.Overlapped{}
	windows.UnlockFileEx(windows.Handle(f.Fd()), 0, 1, 0, &ol)
}
