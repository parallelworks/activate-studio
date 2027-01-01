package remote

import (
	"errors"
	"syscall"
)

// isPipeErr is a write to a pipe nobody reads any more.
func isPipeErr(err error) bool {
	return errors.Is(err, syscall.ERROR_BROKEN_PIPE) || errors.Is(err, syscall.Errno(232)) // ERROR_NO_DATA
}
