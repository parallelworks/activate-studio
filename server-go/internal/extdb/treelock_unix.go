//go:build !windows

package extdb

import (
	"errors"
	"os"

	"golang.org/x/sys/unix"
)

// openLockFile opens the lock file, made where it is not there, never
// through a link: to write who holds it where this account may, else to
// read (another account's, made 0664 less the umask), as flock(2) needs no
// more.
func openLockFile(p string) (*os.File, bool, error) {
	f, err := os.OpenFile(p, os.O_RDWR|os.O_CREATE|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0o664)
	if err == nil {
		return f, true, nil
	}
	if !errors.Is(err, unix.EACCES) && !errors.Is(err, unix.EROFS) {
		return nil, false, err
	}
	f, rerr := os.OpenFile(p, os.O_RDONLY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if rerr != nil {
		return nil, false, err
	}
	return f, false, nil
}

// lockUnsupported says err is a file system's that takes no locks.
func lockUnsupported(err error) bool {
	return errors.Is(err, unix.ENOSYS) || errors.Is(err, unix.ENOLCK) || errors.Is(err, unix.EOPNOTSUPP) || errors.Is(err, unix.ENOTSUP)
}

// flockFile is flock(2); tests change it.
var flockFile = unix.Flock

// tryLock takes f's lock, not waited for: held false where another has it.
// The lock ends with the process.
func tryLock(f *os.File) (bool, error) {
	err := flockFile(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB)
	if errors.Is(err, unix.EWOULDBLOCK) {
		return false, nil
	}
	return err == nil, err
}
