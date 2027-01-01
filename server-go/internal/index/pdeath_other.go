//go:build !linux && !windows

package index

import "syscall"

func parentDeath(*syscall.SysProcAttr) {}
