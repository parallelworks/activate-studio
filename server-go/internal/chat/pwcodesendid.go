package chat

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"slices"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/conversations"
)

// piko's view sends a message or a steer again, under the name it gave the
// first (sendId), while no answer comes: for up to a minute, where the
// machine says it takes names (sendIds). The daemon answers a repeat as it
// did the first, and the chat keeps the message or steer once.

// sendRepeatFor is how long a steer's name is kept: longer than piko sends
// a repeat for (a minute).
const sendRepeatFor = 2 * time.Minute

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
func (m *Module) oneSend(ctx context.Context, convID, sendID string) (release func(), err error) {
	k := convID + "\x00" + sendID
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

// firstSteerSend is whether no steer was kept under this name a moment
// ago, and notes it.
func (m *Module) firstSteerSend(convID, sendID string) bool {
	now := time.Now()
	k := convID + "\x00" + sendID
	m.pw.mu.Lock()
	defer m.pw.mu.Unlock()
	for x, at := range m.pw.steerSends {
		if now.Sub(at) > sendRepeatFor {
			delete(m.pw.steerSends, x)
		}
	}
	if _, seen := m.pw.steerSends[k]; seen {
		return false
	}
	if m.pw.steerSends == nil {
		m.pw.steerSends = map[string]time.Time{}
	}
	m.pw.steerSends[k] = now
	return true
}
