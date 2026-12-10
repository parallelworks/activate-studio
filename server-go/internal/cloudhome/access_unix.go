//go:build !windows

package cloudhome

import "syscall"

// writable says whether the Studio's account can make files in dir.
func writable(dir string) bool { return syscall.Access(dir, 0x2|0x1) == nil }
