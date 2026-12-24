//go:build !linux

package memlimit

import (
	"context"
	"log/slog"
)

// Govern does not measure or stop anything here: that needs Linux's
// process table. The index workers keep to the limit (Jobs, Room), and the
// server's Go runtime collects within its quarter of it.
func Govern(ctx context.Context, log *slog.Logger) {
	retuneServer(Limit())
	OnChange(retuneServer)
}
