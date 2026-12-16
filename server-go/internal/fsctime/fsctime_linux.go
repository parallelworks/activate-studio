//go:build linux

package fsctime

import (
	"os"
	"syscall"
	"time"
)

// Of is fi's ctime.
func Of(fi os.FileInfo) time.Time {
	if s, ok := fi.Sys().(*syscall.Stat_t); ok {
		return time.Unix(int64(s.Ctim.Sec), int64(s.Ctim.Nsec))
	}
	return time.Time{}
}
