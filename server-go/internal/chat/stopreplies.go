package chat

import (
	"context"
	"errors"
	"strings"
	"sync"
	"time"
)

// A reply of the Studio's own assistant runs on past its page (liveturn.go)
// and is stored when it ends. The server's stop ends every reply still
// running, as Stop does, so that what it has is stored: after replyClosedWait
// where the person's own Studio was closed (the desktop window, the Linux
// app's --stop, Ctrl-C), and after replyRestartWait for any other stop (a
// restart for an update, a Studio people sign in to), since people may
// still be at their pages. It ends them with a cause of its own, so that a
// reply ended so is not taken for a person's Stop: it is stored with
// finish reason "closed" or "restarted" and a notice under its words; a
// reply that had said nothing yet keeps the person's message as not sent,
// with why; the messages that waited for it are kept as messages not sent.

// studioStop is the cause a reply is ended with at the server's stop.
type studioStop struct {
	// restart: the Studio starts again (an update, a new folder or port);
	// else it was closed or stopped.
	restart bool
}

func (s *studioStop) Error() string {
	if s.restart {
		return "the Studio restarted"
	}
	return "the Studio was closed"
}

// reason is the finish reason a reply ended so is stored with.
func (s *studioStop) reason() string {
	if s.restart {
		return "restarted"
	}
	return "closed"
}

// notice goes under the words a reply ended so had written.
func (s *studioStop) notice() string {
	if s.restart {
		return replyRestartedNotice
	}
	return replyClosedNotice
}

// unanswered is said of the person's message where the reply had written
// nothing yet: it is kept as not sent.
func (s *studioStop) unanswered() string {
	if s.restart {
		return "The Studio restarted before it answered this. Send it again to get an answer."
	}
	return "The Studio was closed before it answered this. Send it again to get an answer."
}

const (
	replyClosedNotice    = "*The Studio was closed while it was writing this reply, so the reply ends here. Send a message to have it go on.*"
	replyRestartedNotice = "*The Studio restarted while it was writing this reply, so the reply ends here. Send a message to have it go on.*"
)

// withNotice is content with the notice of how it ended under it.
func withNotice(content string, s *studioStop) string {
	if strings.TrimSpace(content) == "" {
		return s.notice()
	}
	return strings.TrimRight(content, "\n") + "\n\n" + s.notice()
}

// withoutNotice is a stored reply's words without such a notice, as they
// go to the model in a later turn's history.
func withoutNotice(content string) string {
	for _, n := range []string{replyClosedNotice, replyRestartedNotice} {
		if strings.HasSuffix(content, n) {
			return strings.TrimRight(strings.TrimSuffix(content, n), "\n")
		}
	}
	return content
}

// stopOf is the server's stop that ended ctx, nil where ctx ended
// otherwise (a person's Stop, the reply's limit) or runs on.
func stopOf(ctx context.Context) *studioStop {
	var s *studioStop
	if errors.As(context.Cause(ctx), &s) {
		return s
	}
	return nil
}

var (
	// replyClosedWait is how long a reply runs on once the person's own
	// Studio was closed; replyRestartWait, at any other stop.
	replyClosedWait  = 2 * time.Second
	replyRestartWait = 20 * time.Second
	// replyStoreWait is how long the stop waits, after ending them, for
	// the replies to be stored.
	replyStoreWait = 5 * time.Second
)

// replyStop is the replies' part in the server's stop.
type replyStop struct {
	mu    sync.Mutex
	cause *studioStop
	// ended is closed once the replies are ended (or none was running).
	ended chan struct{}
	limit time.Time
}

// cutReplies begins the replies' part in the stop (app.OnStopWait): after
// the wait that fits who is left, every reply still running is ended with
// the stop's cause, and one that begins after that is ended at once.
func (m *Module) cutReplies() int {
	restart := m.A.StopReason() == "restart"
	wait := replyRestartWait
	if !restart && m.A.Settings.PersonalInstall() {
		wait = replyClosedWait
	}
	s := &studioStop{restart: restart}
	m.live.mu.Lock()
	m.live.stop.ended = make(chan struct{})
	m.live.stop.limit = time.Now().Add(wait + replyStoreWait)
	n := len(m.live.turns)
	ended := m.live.stop.ended
	m.live.mu.Unlock()
	end := func() {
		m.live.mu.Lock()
		m.live.stop.cause = s
		turns := make([]*liveTurn, 0, len(m.live.turns))
		for _, t := range m.live.turns {
			turns = append(turns, t)
		}
		m.live.mu.Unlock()
		for _, t := range turns {
			t.cut(s)
		}
		close(ended)
	}
	if n == 0 {
		// Nothing to wait for: one that begins now is ended at once.
		end()
		return 0
	}
	m.A.Log.Info("the Studio is stopping while it answers; the replies are stored as they are in at most "+wait.String(), "replies", n)
	time.AfterFunc(wait, end)
	return 0
}

// waitReplies waits until the replies are ended and stored, up to their
// wait and replyStoreWait.
func (m *Module) waitReplies() {
	m.live.mu.Lock()
	ended, limit := m.live.stop.ended, m.live.stop.limit
	m.live.mu.Unlock()
	if ended == nil {
		return
	}
	select {
	case <-ended:
	case <-time.After(time.Until(limit)):
		return
	}
	for {
		m.live.mu.Lock()
		turns := make([]*liveTurn, 0, len(m.live.turns))
		for _, t := range m.live.turns {
			turns = append(turns, t)
		}
		m.live.mu.Unlock()
		if len(turns) == 0 {
			return
		}
		select {
		case <-turns[0].done:
		case <-time.After(time.Until(limit)):
			m.A.Log.Warn("a reply was still being stored when the stop went on", "conversation", turns[0].convID)
			return
		}
	}
}
