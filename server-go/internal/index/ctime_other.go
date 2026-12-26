//go:build !darwin && !linux

package index

import "os"

// ctimeMs is 0 where it is not read, so syncs compare mtimes alone.
func ctimeMs(os.FileInfo) int64 { return 0 }

// stampOf is not read here: every database is looked in.
func stampOf(os.FileInfo) (uint64, int64, bool) { return 0, 0, false }
