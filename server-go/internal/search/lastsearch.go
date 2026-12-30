package search

import (
	"sync"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/libraries"
)

// heard is what the libraries of one search answered: those that did, and
// what was said of those that did not, or in part. What a library's state
// left out before anything was asked (withoutGaps) is not in it.
type heard struct {
	said libraries.Omissions
	mu   sync.Mutex
	ok   map[string]bool
}

func (h *heard) answered(l libraries.Library) {
	if h == nil {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.ok == nil {
		h.ok = map[string]bool{}
	}
	h.ok[l.ID] = true
}

// leaveOut adds what a search found out about a library as it ran.
func (o *ScopeOpts) leaveOut(om libraries.Omission) {
	o.Omitted.Add(om)
	if o.heard != nil {
		o.heard.said.Add(om)
	}
}

// noteLast keeps what the search came to for each library on another
// computer, for its card in Settings. One that was not asked, or whose
// search was stopped by the person, is left as it was.
func (e *Engine) noteLast(libs []libraries.Library, h *heard, started time.Time) {
	said := map[string]*libraries.Omission{}
	for _, o := range h.said.Items() {
		said[o.ID] = &o
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, l := range libs {
		if l.Remote() && !e.readsAsPersonRoot(l.IndexRoot) && (said[l.ID] != nil || h.ok[l.ID]) {
			e.Reg.NoteSearch(l, started, said[l.ID])
		}
	}
}
