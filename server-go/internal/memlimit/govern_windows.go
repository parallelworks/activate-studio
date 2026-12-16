package memlimit

import (
	"context"
	"log/slog"
)

// Govern does not run on Windows: the index workers keep to the limit
// (Jobs) and nothing else does.
func Govern(ctx context.Context, limit uint64, log *slog.Logger) {}
