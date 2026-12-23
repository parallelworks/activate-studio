//go:build !windows

package pikoinstall

import "golang.org/x/sys/unix"

// canWrite asks whether this account may write f, writing nothing.
func canWrite(f string) bool { return unix.Access(f, unix.W_OK) == nil }
