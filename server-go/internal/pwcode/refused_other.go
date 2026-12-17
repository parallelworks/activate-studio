//go:build !windows

package pwcode

import (
	"errors"
	"syscall"
)

// isRefused: a connection refused, nothing listening (refused_windows.go
// for Windows' own error).
func isRefused(err error) bool { return errors.Is(err, syscall.ECONNREFUSED) }
