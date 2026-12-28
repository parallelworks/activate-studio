package chat

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"sync/atomic"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/conversations"
	"github.com/parallelworks/activate-studio/server-go/internal/jsonv"
	"github.com/parallelworks/activate-studio/server-go/internal/pwcode"
)

// A piko chat that went on elsewhere (typed to in a terminal while the
// Studio was closed) takes its place in the list without being opened.
// piko's list of sessions says only when each session was last saved
// (updatedAt), which need not be a turn (a change of its settings may save
// it), so it is not the chat's time: it says which sessions to look at. Where the Studio reads
// that list anyway (ownListing: the chat page's names, which it follows,
// and the Code page's sessions), a chat whose session was saved later than
// its last turn, and than when it was last looked at, has the end of its
// transcript read, once, in the background: the end of its last turn
// becomes the chat's last turn (pikoTurnAt). A session whose settings alone
// changed has no later turn, and moves nothing. Neither the list nor a page
// waits for it.
//
// A chat's last turn that a read moves, here or as the chat is opened,
// tells the person's pages (SetTurned): the names answer counts such moves
// (turned), and the page reads its list of chats again when the count
// changes (web pwcode/chatNames.ts).

// turnedTold is told that a read moved the last turn of a chat of
// username's ("" on a Studio of one), so their pages follow at once; nil
// tells no one (SetTurned).
var turnedTold atomic.Pointer[func(username string)]

// SetTurned has f told when a read moved the last turn of a chat of
// username's: the server reads the person's names again at once on their
// live sockets.
func SetTurned(f func(username string)) { turnedTold.Store(&f) }

var (
	// lookSlack is how much later than a chat's last turn its session may
	// be saved and still be that turn's own save: it is not looked at.
	lookSlack = 2 * time.Second
	// lookAtOnce is how many sessions are looked at at one time, and
	// lookPerList how many one read of the list starts; the rest wait for
	// a later read.
	lookAtOnce  = 4
	lookPerList = 8
	// lookWait is how long one look waits for the session's machine.
	lookWait = 10 * time.Second
)

// lookTail is how many of the last history items a look reads: the turn's
// end is the last item of its turn.
const lookTail = "50"

// turnKey is whose pages a chat of owner's is shown on: "" on a Studio of
// one, where the chats are not anyone's.
func (m *Module) turnKey(owner string) string {
	if !m.A.Cfg.AuthEnabled() {
		return ""
	}
	return owner
}

// viewerTurnKey is turnKey for the viewer of r.
func (m *Module) viewerTurnKey(r *http.Request) string {
	if u := user(r); u != nil {
		return m.turnKey(u.Username)
	}
	return m.turnKey("")
}

// turnedFor is how many times a read has moved a chat of key's since the
// Studio started.
func (m *Module) turnedFor(key string) int {
	m.pw.mu.Lock()
	defer m.pw.mu.Unlock()
	return m.pw.turned[key]
}

// pikoTurnAt moves the chat's last turn to at, the end of its session's
// last turn as a read of the session says it (conversations.PikoTurnAt),
// and tells the owner's pages when it moved.
func (m *Module) pikoTurnAt(conv, session string, at time.Time) {
	if !m.Conv.PikoTurnAt(conv, session, at) {
		return
	}
	c := m.Conv.Get(conv)
	if c == nil {
		return
	}
	key := m.turnKey(c.OwnerName())
	m.pw.mu.Lock()
	if m.pw.turned == nil {
		m.pw.turned = map[string]int{}
	}
	m.pw.turned[key]++
	m.pw.mu.Unlock()
	if tell := turnedTold.Load(); tell != nil && *tell != nil {
		(*tell)(key)
	}
}

// lookAtSessions looks at the sessions of the viewer's chats (own, by
// session) in rows, a list of sessions client gave, whose updatedAt says
// they were saved since their chat's last turn and since they were last
// looked at, and that run no turn now. It starts each look and returns.
func (m *Module) lookAtSessions(own map[string]*conversations.Conversation, client pwcode.Client, rows []*jsonv.Object) {
	if client == nil {
		return
	}
	started := 0
	for _, o := range rows {
		if started >= lookPerList {
			return
		}
		session := jsonv.String(jsonv.Path(o, "id"))
		c := own[session]
		if c == nil || c.PWCode == nil || c.PWCode.Session != session {
			continue
		}
		// A turn that runs has not ended: its session is looked at once it
		// has, as each of its saves would have it looked at again.
		if jsonv.String(jsonv.Path(o, "status")) == "running" {
			continue
		}
		saved, err := time.Parse(time.RFC3339Nano, jsonv.String(jsonv.Path(o, "updatedAt")))
		if err != nil {
			continue
		}
		if last, err := time.Parse(time.RFC3339Nano, c.LastTurn()); err == nil && !saved.After(last.Add(lookSlack)) {
			continue
		}
		convID := c.ID
		if !m.startLook(convID, saved) {
			continue
		}
		started++
		m.pw.bg.Go(func() {
			defer m.endLook(convID, saved)
			// The tail alone, as piko's view reads it first; a daemon
			// without the route (an older pw) is not read whole for it.
			read := func() (any, error) {
				ctx, cancel := context.WithTimeout(context.Background(), lookWait)
				defer cancel()
				return client.Call(ctx, http.MethodGet, "/v1/sessions/"+url.PathEscape(session)+"/transcript?tail="+lookTail+"&older=omit", nil, 0)
			}
			// Read once more where the machine did not answer, or failed
			// (not where it refused: no route, no session).
			v, err := read()
			if de := (*pwcode.DaemonError)(nil); err != nil && !(errors.As(err, &de) && de.Status >= 400 && de.Status < 500) {
				v, err = read()
			}
			if err != nil {
				m.A.Log.Info("piko chat: the end of the session was not read for the list of chats", "conversation", convID, "session", session, "err", err)
				return
			}
			if at := lastTurnEnd(jsonv.Path(v, "tail")); !at.IsZero() {
				m.pikoTurnAt(convID, session, at)
			}
		})
	}
}

// startLook claims the look at a chat's session saved at saved: false
// where one is on its way, a session saved then or later was looked at, or
// lookAtOnce are on their way.
func (m *Module) startLook(convID string, saved time.Time) bool {
	m.pw.mu.Lock()
	defer m.pw.mu.Unlock()
	if m.pw.looking[convID] || len(m.pw.looking) >= lookAtOnce {
		return false
	}
	if at, ok := m.pw.looked[convID]; ok && !saved.After(at) {
		return false
	}
	if m.pw.looking == nil {
		m.pw.looking = map[string]bool{}
	}
	m.pw.looking[convID] = true
	return true
}

// endLook ends a look: the session saved at saved is looked at, whatever
// the look found, and is not looked at again until it is saved later.
func (m *Module) endLook(convID string, saved time.Time) {
	m.pw.mu.Lock()
	defer m.pw.mu.Unlock()
	delete(m.pw.looking, convID)
	if m.pw.looked == nil {
		m.pw.looked = map[string]time.Time{}
	}
	m.pw.looked[convID] = saved
}
