//go:build !windows

package libraries

import "syscall"

// writableDir says whether the Studio's account can make and remove files
// in dir.
func writableDir(dir string) bool { return syscall.Access(dir, 0x2|0x1) == nil }
