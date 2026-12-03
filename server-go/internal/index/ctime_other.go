//go:build !darwin && !linux

package index

import "os"

// ctimeMs is 0 where it is not read, so syncs compare mtimes alone.
func ctimeMs(os.FileInfo) int64 { return 0 }
