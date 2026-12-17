//go:build !linux && !darwin && !windows

package memlimit

import (
	"context"
	"log/slog"
)

// Elsewhere the processes are not read: Govern returns at once, and the
// index workers alone keep to the limit (Jobs, Room).

func SelfRSS() uint64 { return 0 }

func Snapshot(root int) (self uint64, below []Proc, ok bool) { return 0, nil, false }

func cmdline(pid int) []string { return nil }

func adopt(ctx context.Context, limit uint64, log *slog.Logger) bool { return false }

func owner() int { return -1 }

func physical() uint64 { return 0 }

func available() (uint64, bool) { return 0, false }

func tender() func(int, []Proc, map[int]bool) { return func(int, []Proc, map[int]bool) {} }

func stop(u unit, uid int) error { return nil }

func exited(err error) bool { return false }

func FollowParent() {}

func retune(limit, server uint64) {}

// nudge never fires here: the Governor looks on its own clock.
var nudge chan struct{}
