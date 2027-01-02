//go:build !(linux || darwin || freebsd || netbsd || openbsd || dragonfly || windows)

package extract

import (
	"errors"
	"os"
)

var errEntriesHeld = errors.New("the entries are being written")

// lockEntries: no lock here; every write goes on as before the lock.
func lockEntries(*os.File, bool, bool) error { return errors.ErrUnsupported }

func unlockEntries(*os.File) {}
