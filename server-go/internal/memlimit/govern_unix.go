//go:build !windows

package memlimit

import (
	"context"
	"log/slog"
	"os"
	"syscall"
	"time"
)

// Govern keeps the server and every process it started under limit, until
// ctx ends: twice a second it adds up their resident memory, and when the
// sum is over the limit it stops the biggest of the processes (with its
// process group, when it leads one of its own), never the server itself.
// A stopped indexing program is run again with fewer workers by the index
// (internal/index), and a page being drawn is answered with an error.
func Govern(ctx context.Context, limit uint64, log *slog.Logger) {
	if limit == 0 {
		return
	}
	self := os.Getpid()
	selfGroup, _ := syscall.Getpgid(self)
	if _, _, ok := Tree(self); !ok {
		log.Info("memory limit: the processes the server starts cannot be measured here, so only its index workers keep to it", "limit", Describe())
		return
	}
	log.Info("memory limit", "limit", Describe())
	tick := time.NewTicker(500 * time.Millisecond)
	defer tick.Stop()
	var calm time.Time
	warnedSelf := false
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
		total, below, _ := Tree(self)
		if total <= limit || time.Now().Before(calm) {
			continue
		}
		if len(below) == 0 || below[0].RSS < 32<<20 {
			// The server alone: its Go runtime already collects toward
			// the limit (SetMemoryLimit in cmd/studio-server).
			if !warnedSelf {
				log.Warn("memory limit: the server itself is over the limit", "rss", Bytes(total), "limit", Bytes(limit))
				warnedSelf = true
			}
			continue
		}
		warnedSelf = false
		p := below[0]
		s := Stop{PID: p.PID, Name: p.Name, RSS: p.RSS, Total: total, Limit: limit, At: time.Now()}
		group := 0
		if p.PGID == p.PID && p.PGID != selfGroup {
			group = p.PGID
		}
		noteStop(s, group)
		if group > 0 {
			syscall.Kill(-group, syscall.SIGKILL)
		} else {
			syscall.Kill(p.PID, syscall.SIGKILL)
		}
		log.Warn("memory limit: stopped the biggest program the server started", "program", p.Name, "pid", p.PID, "rss", Bytes(p.RSS), "studio", Bytes(total), "limit", Bytes(limit))
		// Memory comes back over a moment; measuring again at once would
		// stop a second program for the first one's pages.
		calm = time.Now().Add(2 * time.Second)
	}
}
