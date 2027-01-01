//go:build !windows

package pikoinstall

import (
	"errors"
	"os"
	"time"

	"golang.org/x/sys/unix"
)

// lockList takes the lock piko's commands take on its list (gofrs/flock:
// flock(2), exclusive, on the list's ".lock" file), waiting up to wait for
// a piko command that holds it. unlock lets it go.
func lockList(p string, wait time.Duration) (unlock func(), err error) {
	f, err := os.OpenFile(p, os.O_RDWR|os.O_CREATE|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0o600)
	if err != nil {
		return nil, err
	}
	end := time.Now().Add(wait)
	for {
		err = unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB)
		if err == nil {
			return func() { _ = unix.Flock(int(f.Fd()), unix.LOCK_UN); f.Close() }, nil
		}
		if !errors.Is(err, unix.EWOULDBLOCK) || time.Now().After(end) {
			f.Close()
			if errors.Is(err, unix.EWOULDBLOCK) {
				return nil, errors.New("its lock was held for longer than " + wait.String())
			}
			return nil, err
		}
		time.Sleep(50 * time.Millisecond)
	}
}
