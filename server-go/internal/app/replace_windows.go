package app

import (
	"errors"
	"os"
	"syscall"
	"time"
)

// replaceFile renames tmp over file. Windows refuses to replace a file
// another process has open without delete sharing, which every Go reader
// opens it with: the shell or a server starting up reading the settings,
// or an antivirus scanning the new copy. Those hold it for moments, so the
// rename is tried again for a while before the refusal stands.
func replaceFile(tmp, file string) error {
	const (
		accessDenied     = syscall.Errno(5)
		sharingViolation = syscall.Errno(32)
	)
	var err error
	for wait := 10 * time.Millisecond; ; wait *= 2 {
		if err = os.Rename(tmp, file); err == nil {
			return nil
		}
		if !errors.Is(err, accessDenied) && !errors.Is(err, sharingViolation) || wait > time.Second {
			return err
		}
		time.Sleep(wait)
	}
}
