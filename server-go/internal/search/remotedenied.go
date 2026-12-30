package search

import (
	"context"
	"sync"

	"github.com/parallelworks/activate-studio/server-go/internal/index"
)

// deniedSink keeps the folders a gufi_query on another computer named as
// ones its account may not open, in a walk that answered: GUFI leaves
// such a folder out, says so on stderr and goes on (exit 0), so the rest
// is searched and the library is said to be searched in part.
type deniedSink struct {
	mu    sync.Mutex
	paths []string
	// asked: gufi_query answered there, with or without them.
	asked bool
}

type deniedSinkKey struct{}

// withDeniedSink is ctx with a sink for those folders.
func withDeniedSink(ctx context.Context) (context.Context, *deniedSink) {
	d := &deniedSink{}
	return context.WithValue(ctx, deniedSinkKey{}, d), d
}

// noteRemoteDenied keeps the folders stderr names as denied, where ctx
// has a sink.
func noteRemoteDenied(ctx context.Context, stderr string) {
	d, _ := ctx.Value(deniedSinkKey{}).(*deniedSink)
	if d == nil {
		return
	}
	var p []string
	if stderr != "" {
		p = index.DeniedPaths(stderr)
	}
	d.mu.Lock()
	d.asked, d.paths = true, append(d.paths, p...)
	d.mu.Unlock()
}

func (d *deniedSink) wasAsked() bool {
	if d == nil {
		return false
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.asked
}

func (d *deniedSink) list() []string {
	if d == nil {
		return nil
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	return append([]string(nil), d.paths...)
}
