package chat

import (
	"context"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/pwcode"
)

// A piko chat's message is the Studio's to send once it has recorded it:
// from then its start (a sign-in check, the session made or checked, the
// message sent) runs on past the request that brought it, as its turn
// does, so a page that lets go of the request leaves the message going to
// piko, once. Only the person's Stop ends it (the conversation's stop
// route, which the page calls on Stop), and pwcodeStartLimit bounds it.

// pwcodeStartLimit is how long a message's start may take with no page.
const pwcodeStartLimit = 10 * time.Minute

// pwStart is a message on its way to its session.
type pwStart struct {
	who    string
	cancel context.CancelFunc
	done   chan struct{}
	// under m.pw.mu: stopped, the person stopped it; sending, it is being
	// sent, which a Stop does not cut (the turn it starts is stopped).
	stopped, sending bool
}

func (m *Module) beginStart(convID, who string, cancel context.CancelFunc) *pwStart {
	s := &pwStart{who: who, cancel: cancel, done: make(chan struct{})}
	m.pw.mu.Lock()
	if m.pw.starts == nil {
		m.pw.starts = map[string]*pwStart{}
	}
	m.pw.starts[convID] = s
	m.pw.mu.Unlock()
	return s
}

// endStart: the message went, or did not; once a start's turn is
// followed, a Stop finds the turn.
func (m *Module) endStart(convID string, s *pwStart) {
	m.pw.mu.Lock()
	defer m.pw.mu.Unlock()
	if m.pw.starts[convID] != s {
		return
	}
	delete(m.pw.starts, convID)
	close(s.done)
}

// startSends marks the message as being sent, and reports whether the
// person stopped it first.
func (m *Module) startSends(s *pwStart) (stopped bool) {
	m.pw.mu.Lock()
	defer m.pw.mu.Unlock()
	s.sending = !s.stopped
	return s.stopped
}

// stopStart is Stop for a message on its way: it is not sent, or the turn
// it started is stopped. ok is false where none is on its way; who stops
// it is its sender (owner, "" with no sign-in).
func (m *Module) stopStart(convID, who string) (ok bool, err error) {
	m.pw.mu.Lock()
	s := m.pw.starts[convID]
	if s != nil && s.who != "" && s.who != who {
		m.pw.mu.Unlock()
		return true, errNotYourReply
	}
	if s != nil {
		s.stopped = true
		if !s.sending {
			s.cancel()
		}
	}
	m.pw.mu.Unlock()
	if s == nil {
		return false, nil
	}
	select {
	case <-s.done:
	case <-time.After(10 * time.Second):
	}
	// Sent as it was stopped: its turn is stopped as the interrupt route
	// stops one.
	m.pw.mu.Lock()
	t := m.pw.running(convID)
	if t != nil && t.stopped {
		t = nil
	} else if t != nil {
		t.stopped = true
	}
	m.pw.mu.Unlock()
	if t != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		if _, err := pwcode.InterruptSession(ctx, t.client, t.link.Session); err != nil {
			m.pw.mu.Lock()
			t.stopped = false
			m.pw.mu.Unlock()
			return true, err
		}
		select {
		case <-t.done:
		case <-time.After(10 * time.Second):
		}
	}
	return true, nil
}
