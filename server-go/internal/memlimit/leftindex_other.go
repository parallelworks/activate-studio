//go:build !darwin

package memlimit

import "log/slog"

// EndLeftIndexWriters ends nothing here: Linux ends the index's programs
// with their parent (Pdeathsig), and on Windows the window's job object
// ends the server's whole tree.
func EndLeftIndexWriters(log *slog.Logger, indexBase string, own bool) int { return 0 }
