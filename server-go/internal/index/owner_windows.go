package index

import "os"

func matchOwner(string, os.FileInfo) error { return nil }

// uidOf: Windows names no owner by a number.
func uidOf(os.FileInfo) int64 { return -1 }
