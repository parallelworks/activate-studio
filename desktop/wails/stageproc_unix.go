//go:build !windows

package main

import (
	"errors"
	"syscall"
)

// procAlive: a process numbered pid runs (one of another account's counts).
func procAlive(pid int) bool {
	err := syscall.Kill(pid, 0)
	return err == nil || errors.Is(err, syscall.EPERM)
}
