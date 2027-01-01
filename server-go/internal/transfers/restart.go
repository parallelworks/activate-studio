package transfers

import (
	"context"

	"github.com/parallelworks/activate-studio/server-go/internal/unread"
)

// Restore settles what a stop left: a transfer queued, running or being
// checked is marked interrupted and its staging folder cleared (resuming an
// rsync or CONDUIT job is for a later round); one waiting for approval is
// cancelled, since the approval card went with the process. It runs once at
// start.
func (s *Service) Restore(ctx context.Context) {
	s.store.mu.Lock()
	var all []*rec
	for _, r := range s.store.active {
		all = append(all, r)
	}
	s.store.mu.Unlock()
	s.settle(ctx, all)
}

// activeReadable is the refusal of a new transfer while the list of
// transfers under way cannot be read: a new one would write over it. It is
// read again here, and once it reads, the transfers it holds, from before
// this start, are settled as a start settles them.
func (s *Service) activeReadable(ctx context.Context) error {
	s.store.mu.Lock()
	if s.store.activeErr == nil {
		s.store.mu.Unlock()
		return nil
	}
	added := s.store.readActive()
	err := s.store.activeErr
	s.store.mu.Unlock()
	if len(added) > 0 {
		// Apart from the request: clearing a staging folder may wait on a
		// place that does not answer, and the page may go meanwhile.
		go s.settle(context.WithoutCancel(ctx), added)
	}
	if unread.Refuses(err) {
		return err
	}
	return nil
}

// settle is Restore for the transfers all.
func (s *Service) settle(ctx context.Context, all []*rec) {
	for _, r := range all {
		switch r.State {
		case StateQueued, StateRunning, StateVerifying:
			s.clearStaging(ctx, r)
			s.finish(r, StateInterrupted, "the Studio stopped while it ran")
		case StateAwaiting:
			s.finish(r, StateCancelled, "the Studio restarted before approval")
		}
	}
}

func (s *Service) clearStaging(ctx context.Context, r *rec) {
	if r.Stage == "" {
		return
	}
	v := Viewer{ID: r.Owner, AuthOn: r.Owner != ""}
	if s.viewerFor != nil {
		v = s.viewerFor(r.Owner)
	}
	c, cancel := context.WithTimeout(ctx, leftWait)
	defer cancel()
	l, err := s.resolve(c, v, r.Destination.Location)
	if err == nil && l.fs == nil {
		err = errNoFS
	}
	if err == nil {
		// Recorded before the removal is tried, for a transfer from
		// before records were kept (left.go).
		s.recordStage(r, l)
		err = l.fs.RemoveStaging(c, r.Stage)
	}
	s.store.mu.Lock()
	if err != nil {
		r.event(s.now(), "The staging folder %s could not be cleared: %s", r.Stage, messageOf(err))
	} else {
		r.event(s.now(), "The staging folder was cleared")
	}
	s.store.mu.Unlock()
	if err == nil {
		s.left.drop(r.ID)
	} else {
		s.armLeft()
	}
}

type noFS struct{}

func (noFS) Error() string { return "the location cannot be reached" }

var errNoFS error = noFS{}
