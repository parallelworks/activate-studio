package chat

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/conversations"
	"github.com/parallelworks/activate-studio/server-go/internal/jsonv"
	"github.com/parallelworks/activate-studio/server-go/internal/pwcode"
)

// A message the session's view sends goes to the session itself. The
// Studio keeps it in its own copy of the chat, which its list and search
// read, with the reply, which it follows. One sent while a turn runs waits
// in pw code for that turn to end, and has a turn and a reply of its own.

// recordSent keeps a message the view sent, and follows its reply: from
// after, the session's last event before it, and by the turn pw code's
// answer to it (sent) names, where it named one. One the view named
// (sendID) is kept under an id made from the name.
func (m *Module) recordSent(r *http.Request, c *conversations.Conversation, t *pwTarget, text, sendID string, after int64, sent any) {
	// The Code page's own pane: no chat holds it.
	if c.ID == "" {
		return
	}
	m.giveWaitingName(r, c, t)
	m.notGone(c)
	if strings.TrimSpace(text) == "" {
		return
	}
	owner := ""
	if u := user(r); u != nil {
		owner = u.Username
	}
	msgID := sentMessageID(sendID, m.pw.stamp())
	m.Conv.RecordUserTurn(c.ID, msgID, text, openAt(m.Conv.Get(c.ID)), owner)
	link := *c.PWCode
	tctx, cancel := context.WithTimeout(context.Background(), pwcodeTurnLimit)
	turn := &pwTurn{m: m, convID: c.ID, link: &link, parent: &msgID, started: time.Now(), done: make(chan struct{}), reads: t.client,
		id: jsonv.String(jsonv.Path(sent, "turnId")), waits: jsonv.Truthy(jsonv.Path(sent, "queued")), cancel: cancel}
	m.follow(turn)
	events := make(chan *jsonv.Object, 256)
	followErr := make(chan error, 1)
	m.pw.bg.Go(func() {
		followErr <- pwcode.Follow(tctx, t.client, link.Session, after, func(ev *jsonv.Object) bool {
			select {
			case events <- ev:
				return true
			case <-tctx.Done():
				return false
			}
		})
		close(events)
	})
	if turn.waits && turn.id != "" {
		// Kept as a steer is until its turn begins: a daemon that ends
		// first loses it, with no word (pwcodesteers.go).
		m.Conv.AddPikoSteer(c.ID, conversations.PikoSteer{Session: link.Session, Turn: turn.id, After: msgID, Message: msgID, At: m.Conv.Now(), Text: text, Owner: owner})
		m.pw.bg.Go(func() { m.watchWait(tctx, t.client, turn) })
	}
	m.pw.bg.Go(func() {
		defer cancel()
		turn.run(events, followErr)
	})
}

// openAt is the message a chat is open at, which the next one follows.
func openAt(c *conversations.Conversation) *string {
	if c == nil {
		return nil
	}
	if c.ActiveBranchID != nil && *c.ActiveBranchID != "" {
		return c.ActiveBranchID
	}
	if n := len(c.Messages); n > 0 {
		return &c.Messages[n-1].ID
	}
	return nil
}

// begun: an event of the turn's own came.
func (t *pwTurn) begun() {
	t.m.pw.mu.Lock()
	waited := t.waits
	if t.waits {
		t.waits, t.started = false, time.Now()
	}
	t.m.pw.mu.Unlock()
	if waited && t.parent != nil {
		t.m.dropWaiting(t.convID, *t.parent)
	}
}

func (t *pwTurn) isDropped() bool {
	t.m.pw.mu.Lock()
	defer t.m.pw.mu.Unlock()
	return t.dropped
}

// withdrawn takes back a message that waited in the chat's session, which
// its view withdrew there.
func (m *Module) withdrawn(convID, turnID string) {
	m.pw.mu.Lock()
	ts := m.pw.turns[convID]
	i := slices.IndexFunc(ts, func(t *pwTurn) bool { return t.id == turnID && t.waits })
	if i < 0 {
		m.pw.mu.Unlock()
		return
	}
	t := ts[i]
	t.dropped = true
	m.pw.mu.Unlock()
	m.Conv.WithdrawUserTurn(convID, *t.parent)
	m.dropWaiting(convID, *t.parent)
	t.cancel()
}

// waitCheck is how often a session is asked whether a message still waits,
// where pwState.waitCheck names no other.
const waitCheck = 30 * time.Second

// watchWait ends the following of a message that will have no turn: taken
// back in a terminal or in PW Code on the web, or lost with a pw code that
// restarted. No event says so, but a session with a message waiting is
// never at rest; two looks, since the turn may have come and gone with its
// events still on their way. The message stays in the chat, unanswered.
func (m *Module) watchWait(ctx context.Context, client pwcode.Client, t *pwTurn) {
	every := m.pw.waitCheck
	if every == 0 {
		every = waitCheck
	}
	tick := time.NewTicker(every)
	defer tick.Stop()
	noTranscript := false
	for rest := 0; rest < 2; {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
		m.pw.mu.Lock()
		waits := t.waits
		m.pw.mu.Unlock()
		if !waits {
			return
		}
		s, err := waitStatus(ctx, client, t.link.Session, &noTranscript)
		if err != nil {
			continue
		}
		if s == "idle" || s == "live_elsewhere" {
			rest++
		} else {
			rest = 0
		}
	}
	m.pw.mu.Lock()
	t.dropped = t.waits
	gone := t.dropped
	m.pw.mu.Unlock()
	if gone {
		m.A.Log.Info("piko chat: a message that waited for its turn will have none", "conversation", t.convID, "session", t.link.Session)
		t.cancel()
	}
}

// waitStatus is session id's status, as watchWait asks it (sessionTail).
func waitStatus(ctx context.Context, client pwcode.Client, id string, noTranscript *bool) (string, error) {
	d, err := sessionTail(ctx, client, id, noTranscript)
	if err != nil {
		return "", err
	}
	return jsonv.String(jsonv.Path(d, "status")), nil
}

// sessionTail is where session id stands (its status, lastSeq, what waits
// in it), read from the end of its transcript: its last item, pictures by
// reference, not the whole session with every picture's data. Where piko
// refuses that read (it answers with an error), it is the session with its
// pictures by reference, as the session was read before; where the
// machine's piko has no transcript (noTranscript, then set, so the next
// read does not ask), the same. Where piko does not answer (stalled, not
// reached, the request ended), the read ends there, as one read of the
// session did: the person is not kept waiting twice as long.
func sessionTail(ctx context.Context, client pwcode.Client, id string, noTranscript *bool) (any, error) {
	route := "/v1/sessions/" + url.PathEscape(id)
	if !*noTranscript {
		v, err := client.Call(ctx, http.MethodGet, route+"/transcript?"+url.Values{"tail": {"1"}, "older": {"omit"}, "previews": {"refs"}}.Encode(), nil, 0)
		if err == nil {
			if tail := jsonv.Path(v, "tail"); tail != nil {
				v = tail
			}
			return v, nil
		}
		de := (*pwcode.DaemonError)(nil)
		if !errors.As(err, &de) || de.Unreached || de.Status == 0 {
			return nil, err
		}
		if de.Status == http.StatusNotFound || de.Status == http.StatusMethodNotAllowed {
			*noTranscript = true
		}
	}
	return client.Call(ctx, http.MethodGet, route+"?previews=refs", nil, 0)
}
