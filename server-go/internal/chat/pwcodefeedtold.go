package chat

import (
	"context"
	"strconv"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/jsonv"
	"github.com/parallelworks/activate-studio/server-go/internal/pwcode"
)

// A page keeps the transcripts of the sessions it opened, and opens a
// session's feed again from the last frame it had (after): after a drop,
// and when the chat is opened again. A piko daemon that started since (piko
// ended mid-reply, was upgraded, or the computer restarted), or that let
// the session go while it was idle, has not taken the session up. It holds
// such a feed and sends nothing on it until something takes the session up,
// so a page showing a turn running never hears that the turn ended: it
// shows it working, with its stop button, for as long as it is open.
//
// Once piko takes the session up, it answers a cursor from before with
// replay_truncated, and the page reads the session again and draws it as
// it is. Where the daemon cannot replay from the cursor (the session's
// read has no lastSeq: piko does not hold it), the Studio sends the page
// that frame first, at once. Once for each page and cursor: a page that
// opens its feed again from the same cursor has read the session since,
// and is not told again (feedToldFor), so a page that keeps reconnecting
// to a session no daemon takes up reads it once.

// feedToldFor is how long a page and cursor once told is not told again.
const feedToldFor = 10 * time.Minute

// feedToldMax is how many pages and cursors are kept; the oldest goes.
const feedToldMax = 1024

// feedFrom is how long the session's read before its feed may take.
const feedFrom = 3 * time.Second

// staleFeedFrame is what a session's feed opened from after for page (the
// page's own id for itself, "" where it gave none) is sent first: the
// replay_truncated piko sends a cursor it cannot replay from, where the
// daemon does not hold the session, else "".
func (m *Module) staleFeedFrame(ctx context.Context, client pwcode.Client, session, page string, after int64) string {
	if after <= 0 || client == nil {
		return ""
	}
	rctx, cancel := context.WithTimeout(ctx, feedFrom)
	defer cancel()
	d, err := pwcode.GetSession(rctx, client, session)
	if err != nil {
		return ""
	}
	if n, ok := jsonv.Num(jsonv.Path(d, "lastSeq")); ok && n > 0 {
		return ""
	}
	if len(page) > 64 {
		page = page[:64]
	}
	if !m.tellFeed(session + "\x00" + page + "\x00" + strconv.FormatInt(after, 10)) {
		return ""
	}
	return `{"type":"replay_truncated","seq":` + strconv.FormatInt(after, 10) + `}`
}

// tellFeed counts key as told now: false where it was told within
// feedToldFor.
func (m *Module) tellFeed(key string) bool {
	m.pw.mu.Lock()
	defer m.pw.mu.Unlock()
	now := m.pwNowLocked()
	if at, ok := m.pw.feedTold[key]; ok && now.Sub(at) < feedToldFor {
		return false
	}
	if m.pw.feedTold == nil {
		m.pw.feedTold = map[string]time.Time{}
	}
	oldest, first := "", time.Time{}
	for k, at := range m.pw.feedTold {
		if now.Sub(at) >= feedToldFor {
			delete(m.pw.feedTold, k)
		} else if oldest == "" || at.Before(first) {
			oldest, first = k, at
		}
	}
	if len(m.pw.feedTold) >= feedToldMax && oldest != "" {
		delete(m.pw.feedTold, oldest)
	}
	m.pw.feedTold[key] = now
	return true
}
