//go:build !linux

package memlimit

import (
	"context"
	"log/slog"
)

// Govern does not run here: it needs Linux's process table. The index
// workers keep to the limit (Jobs, Room) and nothing else does.
func Govern(ctx context.Context, limit uint64, log *slog.Logger) {}
