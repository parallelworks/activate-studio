package chat

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"slices"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/conversations"
	"github.com/parallelworks/activate-studio/server-go/internal/jsonv"
)

// piko's view sends a message or a steer again, under the name it gave the
// first (sendId), while no answer comes: for up to a minute, where the
// machine says it takes names (sendIds). The Studio gives a repeat the
// answer the daemon gave the first, without asking the daemon again: a
// daemon restarted in between has forgotten the name and would take it as
// new. The chat keeps the message or steer once.

// sendRepeatFor is how long the answer to a named send is kept: longer
// than piko sends a repeat for (a minute).
const sendRepeatFor = 2 * time.Minute

// sentAnswer is the daemon's answer to a named send, as JSON.
type sentAnswer struct {
	at  time.Time
	raw []byte
}

// sendKey is a named send's place: the chat, or for a session the Code
// page's pane directs (no chat), the viewer, machine and session; then the
// route and the name.
func sendKey(r *http.Request, c *conversations.Conversation, route, sendID string) string {
	where := c.ID
	if where == "" {
		where = "pane\x00" + userID(r) + "\x00" + r.PathValue("machine") + "\x00" + c.PWCode.Session
	}
	return where + "\x00" + route + "\x00" + sendID
}

// keepAnswer keeps the daemon's answer to a named send that succeeded, and
// drops those older than sendRepeatFor.
func (m *Module) keepAnswer(k string, v any) {
	raw, err := jsonv.Marshal(v)
	if err != nil {
		return
	}
	now := time.Now()
	m.pw.mu.Lock()
	defer m.pw.mu.Unlock()
	for x, a := range m.pw.answers {
		if now.Sub(a.at) > sendRepeatFor {
			delete(m.pw.answers, x)
		}
	}
	if m.pw.answers == nil {
		m.pw.answers = map[string]sentAnswer{}
	}
	m.pw.answers[k] = sentAnswer{at: now, raw: raw}
}

// answerKept is the answer kept for a named send, if one was kept a moment
// ago.
func (m *Module) answerKept(k string) (any, bool) {
	m.pw.mu.Lock()
	a, ok := m.pw.answers[k]
	m.pw.mu.Unlock()
	if !ok || time.Since(a.at) > sendRepeatFor {
		return nil, false
	}
	v, err := jsonv.Decode(a.raw)
	return v, err == nil
}

// sentMessageID is the chat's id of a message the view sent: one with a
// name keeps an id made from it, so a repeat finds the message the first
// kept, after a restart too.
func sentMessageID(sendID, stamp string) string {
	if sendID == "" {
		return "pwu-" + stamp
	}
	sum := sha256.Sum256([]byte(sendID))
	return "pwu-s" + hex.EncodeToString(sum[:10])
}

// sentBefore is whether the chat keeps a message the view sent under this
// name.
func (m *Module) sentBefore(convID, sendID string) bool {
	if sendID == "" {
		return false
	}
	c := m.Conv.Get(convID)
	if c == nil {
		return false
	}
	id := sentMessageID(sendID, "")
	return slices.ContainsFunc(c.Messages, func(x conversations.Message) bool { return x.ID == id })
}

// oneSend lets one send of a name through at a time in a chat: a repeat
// that comes while the first is still on its way (the page gave up on it,
// the Studio did not) waits for it to be kept.
func (m *Module) oneSend(ctx context.Context, k string) (release func(), err error) {
	for {
		m.pw.mu.Lock()
		ahead, busy := m.pw.sending[k]
		if !busy {
			if m.pw.sending == nil {
				m.pw.sending = map[string]chan struct{}{}
			}
			mine := make(chan struct{})
			m.pw.sending[k] = mine
			m.pw.mu.Unlock()
			return func() {
				m.pw.mu.Lock()
				delete(m.pw.sending, k)
				m.pw.mu.Unlock()
				close(mine)
			}, nil
		}
		m.pw.mu.Unlock()
		select {
		case <-ahead:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
}
