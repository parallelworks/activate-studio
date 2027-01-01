//go:build !windows

package remote

import (
	"errors"
	"syscall"
)

// isPipeErr is a write to a pipe nobody reads any more.
func isPipeErr(err error) bool { return errors.Is(err, syscall.EPIPE) }
