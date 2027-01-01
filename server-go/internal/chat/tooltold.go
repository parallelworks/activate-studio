package chat

import (
	"net/http"
	"sync"

	"github.com/parallelworks/activate-studio/server-go/internal/conversations"
)

// A change of Scope made while a session's turn runs (a steer or Send now
// from piko's view, or the Scope menu with no message at all) counts from
// the session's next tool call, and the session is told of it by the first
// Studio tool answer after it: the words, once, above the answer
// (studioWords), as its next message would have said them. That answer
// counts as told, so the next message does not say them again. Only a
// change of libraries or labels is told there; a library renamed, or the
// same Scope in other words, goes with the next message as before, and a
// chat whose Scope did not change gets its answers as they are. An answer
// that failed, or that did not reach the session, leaves the change to
// the next answer. Of calls at the same time, one carries it
// (toolToldMu). The words are not in what the page draws a tool's row
// from (structuredContent), and the page never gets them (toldcut.go).

// toolToldMu makes one of a session's calls at a time carry a change.
var toolToldMu sync.Mutex

// toolTold is what a Studio tool answer in chat is to carry of a change
// of its Scope the session was not told of, "" for nothing, and what
// undoes that it counts as told, for an answer that did not reach the
// session.
func (m *Module) toolTold(r *http.Request, chat *chatToken) (string, func()) {
	if chat == nil || chat.Conv == "" {
		return "", nil
	}
	toolToldMu.Lock()
	defer toolToldMu.Unlock()
	c := m.Conv.Get(chat.Conv)
	if c == nil {
		return "", nil
	}
	if chat.Harness != "" {
		return m.harnessToolTold(r, c, chat.Harness)
	}
	l := c.PWCode
	if l == nil || l.Session == "" || l.Relay || l.Untold {
		return "", nil
	}
	was := m.toldOf(r, l.Library, l.LabelScope, l.ScopeTold, l.ScopeNote)
	now := m.scopeHeld(r, l.Library, l.LabelScope, m.scopeWords(r, l.Library, l.LabelScope))
	if kind, _ := scopeToTell(was, now); kind != tellChanged {
		return "", nil
	}
	session, beforeNote, beforeTold := l.Session, l.ScopeNote, l.ScopeTold
	if !m.changeLink(c, func(l *conversations.PWCodeLink) {
		l.ScopeNote, l.ScopeTold = now.Note, now
	}) {
		return "", nil
	}
	return scopeLine(was, now), func() {
		m.Conv.UpdatePWCode(chat.Conv, session, func(l *conversations.PWCodeLink) {
			if sameTold(l.ScopeTold, now) {
				l.ScopeNote, l.ScopeTold = beforeNote, beforeTold
			}
		})
	}
}

// harnessToolTold is toolTold for a chat an outside harness answers, in
// the words its next message would have had (harnessScopeWords).
func (m *Module) harnessToolTold(r *http.Request, c *conversations.Conversation, harness string) (string, func()) {
	l := c.Harness
	if l == nil || l.ID != harness || l.Session == "" {
		return "", nil
	}
	was := m.toldOf(r, l.Library, l.LabelScope, l.ScopeTold, l.ScopeNote)
	now := m.scopeHeld(r, l.Library, l.LabelScope, m.scopeWords(r, l.Library, l.LabelScope))
	if kind, _ := scopeToTell(was, now); kind != tellChanged {
		return "", nil
	}
	beforeNote, beforeTold := l.ScopeNote, l.ScopeTold
	m.Conv.UpdateHarness(c.ID, l.ID, func(l *conversations.HarnessLink) {
		l.ScopeNote, l.ScopeTold = now.Note, now
	})
	return harnessScopeWords(was, now, l), func() {
		m.Conv.UpdateHarness(c.ID, harness, func(l *conversations.HarnessLink) {
			if sameTold(l.ScopeTold, now) {
				l.ScopeNote, l.ScopeTold = beforeNote, beforeTold
			}
		})
	}
}
