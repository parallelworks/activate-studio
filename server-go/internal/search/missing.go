package search

import (
	"context"
	"sync"

	"github.com/parallelworks/activate-studio/server-go/internal/index"
)

// missingSink keeps the folders a walk's gufi_query named as not there: a
// root that was deleted or moved, or a folder of one. GUFI says so on
// stderr and goes on (exit 0), so without it a library whose index is
// gone would be taken to have been searched and to have nothing.
type missingSink struct {
	mu    sync.Mutex
	paths []string
}

type missingSinkKey struct{}

// withMissingSink is ctx with a sink for those folders.
func withMissingSink(ctx context.Context) (context.Context, *missingSink) {
	m := &missingSink{}
	return context.WithValue(ctx, missingSinkKey{}, m), m
}

// noteMissing keeps the folders stderr names as not there, where ctx has
// a sink.
func noteMissing(ctx context.Context, stderr string) {
	m, _ := ctx.Value(missingSinkKey{}).(*missingSink)
	if m == nil || stderr == "" {
		return
	}
	p := index.MissingPaths(stderr)
	if len(p) == 0 {
		return
	}
	m.mu.Lock()
	m.paths = append(m.paths, p...)
	m.mu.Unlock()
}

func (m *missingSink) list() []string {
	if m == nil {
		return nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]string(nil), m.paths...)
}
