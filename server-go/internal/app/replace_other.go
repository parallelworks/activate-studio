//go:build !windows

package app

import "os"

// replaceFile renames tmp over file, which an open reader cannot stop
// outside Windows.
func replaceFile(tmp, file string) error { return os.Rename(tmp, file) }
