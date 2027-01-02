package search

import (
	"context"
	"path/filepath"
	"sync"

	"github.com/parallelworks/activate-studio/server-go/internal/gufi"
	"github.com/parallelworks/activate-studio/server-go/internal/libraries"
)

// unreadSink keeps the folders a gufi_query named as ones it did not read
// (gufi.Unread), in a walk that answered: GUFI leaves such a folder out,
// says so on stderr and goes on (exit 0), so the rest is read and the
// library is said to be searched, or a query of it answered, in part. A
// walk as the person (Target.AsPerson) is not heard: what their account may
// not open is not told.
type unreadSink struct {
	mu sync.Mutex
	u  gufi.Unread
	// asked: gufi_query answered, with or without them.
	asked bool
}

type unreadSinkKey struct{}

// withUnreadSink is ctx with a sink for those folders.
func withUnreadSink(ctx context.Context) (context.Context, *unreadSink) {
	d := &unreadSink{}
	return context.WithValue(ctx, unreadSinkKey{}, d), d
}

// noteUnread keeps the folders stderr names as not read, where ctx has a
// sink; cut: stderr was not kept whole.
func noteUnread(ctx context.Context, stderr string, cut bool) {
	d, _ := ctx.Value(unreadSinkKey{}).(*unreadSink)
	if d == nil {
		return
	}
	u := gufi.UnreadOf(stderr, cut)
	d.mu.Lock()
	d.asked = true
	d.u.Add(u)
	d.mu.Unlock()
}

func (d *unreadSink) wasAsked() bool {
	if d == nil {
		return false
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.asked
}

func (d *unreadSink) said() gufi.Unread {
	if d == nil {
		return gufi.Unread{}
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.u
}

// unreadIn is what l is said to lack for the folders of its index a walk
// did not read (u) or found not there (missing), or nil; nil for the shared
// library read as the person.
func (e *Engine) unreadIn(l libraries.Library, u gufi.Unread, missing []string) *libraries.Omission {
	if u.None() && len(missing) == 0 || e.personRoot(l.IndexRoot) {
		return nil
	}
	root, _ := filepath.Abs(l.IndexRoot)
	if l.Remote() {
		var err error
		if root, err = e.RemoteIndexRoot(l.IndexRoot); err != nil {
			return nil
		}
	}
	om := &libraries.Omissions{}
	if why, partial, quiet := libraries.UnreadReason(l, root, u); why != "" {
		om.Add(libraries.Omission{ID: l.ID, Label: l.Label, Reason: why, Partial: partial, Quiet: quiet})
	}
	if why, partial := libraries.MissingReason(l, root, missing); why != "" {
		om.Add(libraries.Omission{ID: l.ID, Label: l.Label, Reason: why, Partial: partial})
	}
	if list := om.Items(); len(list) > 0 {
		return &list[0]
	}
	return nil
}

// heedUnread is ctx for one library's query, and what its walks did not
// read of it, once they have run.
func (e *Engine) heedUnread(ctx context.Context, l libraries.Library) (context.Context, func() *libraries.Omission) {
	ctx, missing := withMissingSink(ctx)
	ctx, sink := withUnreadSink(ctx)
	return ctx, func() *libraries.Omission { return e.unreadIn(l, sink.said(), missing.list()) }
}
