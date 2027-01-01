package chat

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/conversations"
	"github.com/parallelworks/activate-studio/server-go/internal/pwcode"
	"github.com/parallelworks/activate-studio/server-go/internal/reqbody"
)

// A piko chat's message is the Studio's to send once it has recorded it:
// from then its start (a sign-in check, the session made or checked, the
// message sent) runs on past the request that brought it, as its turn
// does, so a page that lets go of the request leaves the message going to
// piko, once. Only the person's Stop ends it (the conversation's stop
// route, which the page calls on Stop), and pwcodeStartLimit bounds it.
// A second message sent meanwhile waits for it (pwStart.ahead).

// pwcodeStartLimit is how long a message's start may take with no page.
const pwcodeStartLimit = 10 * time.Minute

// pwStart is a message on its way to its session. A chat's starts go
// one at a time, in the order their messages were recorded: one waits for
// the one before it (ahead) and goes to the session that one made.
type pwStart struct {
	who    string
	cancel context.CancelFunc
	done   chan struct{}
	ahead  *pwStart
	// msgID is its message; again is what a Retry of it is (retryOf).
	msgID, again string
	// sent is msgID once it went to the session: the next start's message
	// goes after it, and need not tell the session of it.
	sent string
	// under m.pw.mu: stopped, the person stopped it; sending, it is being
	// sent, which a Stop does not cut (the turn it starts is stopped).
	stopped, sending bool
}

// recordStart records the person's message and its start together, so
// that a chat's starts are in the order of its messages.
func (m *Module) recordStart(record func(), convID, who, msgID, again string, cancel context.CancelFunc) *pwStart {
	m.pw.order.Lock()
	defer m.pw.order.Unlock()
	record()
	s := &pwStart{who: who, cancel: cancel, done: make(chan struct{}), msgID: msgID, again: again}
	m.pw.mu.Lock()
	if m.pw.starts == nil {
		m.pw.starts = map[string][]*pwStart{}
	}
	if ss := m.pw.starts[convID]; len(ss) > 0 {
		s.ahead = ss[len(ss)-1]
	}
	m.pw.starts[convID] = append(m.pw.starts[convID], s)
	m.pw.mu.Unlock()
	return s
}

// waitAhead waits for the start before s in its chat to end; err is
// ctx's where s is stopped or out of time first.
func waitAhead(ctx context.Context, s *pwStart) error {
	if s.ahead == nil {
		return nil
	}
	select {
	case <-s.ahead.done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// endStart: the message went, or did not; once a start's turn is
// followed, a Stop finds the turn.
func (m *Module) endStart(convID string, s *pwStart) {
	m.pw.mu.Lock()
	defer m.pw.mu.Unlock()
	ss := m.pw.starts[convID]
	i := slices.Index(ss, s)
	if i < 0 {
		return
	}
	ss = slices.Delete(ss, i, i+1)
	if len(ss) == 0 {
		delete(m.pw.starts, convID)
	} else {
		m.pw.starts[convID] = ss
	}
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

// retryOf is what makes a message a Retry of another: a new message (the
// ui's Retry sends one) with the same parent, words and attachments.
// Another with the same parent is a message of its own: one from a
// second window on the chat, or an edit.
func retryOf(own sentMessage, parent string) string {
	return parent + "\x00" + own.content + "\x00" + strings.Join(own.attached, "\x00")
}

// onItsWay reports whether the message again names (retryOf) is on its
// way to its session or answered there now: a Retry of it would send it
// again.
func (m *Module) onItsWay(convID, again string) bool {
	m.pw.mu.Lock()
	defer m.pw.mu.Unlock()
	for _, s := range m.pw.starts[convID] {
		if s.again == again {
			return true
		}
	}
	for _, t := range m.pw.turns[convID] {
		if t.again == again {
			return true
		}
	}
	return false
}

// stoppedStart reports whether the person stopped s.
func (m *Module) stoppedStart(s *pwStart) bool {
	m.pw.mu.Lock()
	defer m.pw.mu.Unlock()
	return s.stopped
}

// pikoAtWork is what /generating says of a piko message on its way or a
// piko turn that runs: it has no words for the page yet (the session's
// view shows them), only that piko is at work. nil when neither.
func (m *Module) pikoAtWork(convID string) any {
	m.pw.mu.Lock()
	defer m.pw.mu.Unlock()
	id := ""
	if ss := m.pw.starts[convID]; len(ss) > 0 {
		id = ss[0].msgID
	} else if t := m.pw.running(convID); t != nil && t.parent != nil {
		id = *t.parent
	} else {
		return nil
	}
	return reqbody.O("messageId", "piko-"+id, "content", "", "reasoning", "", "piko", true)
}

// stopStart is Stop for the chat's messages on their way: those not yet
// sent are not, and a turn one started is stopped. ok is false where none
// is on its way; who stops them is their sender (owner, "" with no
// sign-in).
func (m *Module) stopStart(convID, who string) (ok bool, err error) {
	m.pw.mu.Lock()
	ss := slices.Clone(m.pw.starts[convID])
	for _, s := range ss {
		if s.who != "" && s.who != who {
			m.pw.mu.Unlock()
			return true, errNotYourReply
		}
	}
	for _, s := range ss {
		s.stopped = true
		if !s.sending {
			s.cancel()
		}
	}
	m.pw.mu.Unlock()
	if len(ss) == 0 {
		return false, nil
	}
	for _, s := range ss {
		select {
		case <-s.done:
		case <-time.After(10 * time.Second):
		}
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

// startContext is the chat's turns the session has not seen that go with
// msgID: those after the last it has seen (or after the message the start
// before it sent), up to msgID, and never one recorded after msgID, which
// goes with its own start.
func startContext(c *conversations.Conversation, fresh bool, s *pwStart, msgID string, current ...string) string {
	after := contextAfter(c, fresh)
	at := func(id string) int {
		return slices.IndexFunc(c.Messages, func(mm conversations.Message) bool { return mm.ID == id })
	}
	if a := s.ahead; a != nil && a.sent != "" && !fresh && at(a.sent) > at(after) {
		after = a.sent
	}
	upto := ""
	switch i := at(msgID); {
	case i == 0:
		return ""
	case i > 0:
		upto = c.Messages[i-1].ID
	}
	return contextBetween(c, forPiko, after, upto, current...)
}
