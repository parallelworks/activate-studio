//go:build !linux

package memlimit

import "log/slog"

// KeepTemp leaves the temporary folder as it is here: a Mac's and
// Windows's are on disk.
func KeepTemp(base string, log *slog.Logger) {}
