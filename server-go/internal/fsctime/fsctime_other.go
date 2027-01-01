//go:build !darwin && !linux

package fsctime

import (
	"os"
	"time"
)

// Of is the zero time: the ctime is read on Linux and macOS.
func Of(os.FileInfo) time.Time { return time.Time{} }
