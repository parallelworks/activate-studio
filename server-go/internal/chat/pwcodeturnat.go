package chat

import (
	"encoding/json"
	"io"
	"strings"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/conversations"
	"github.com/parallelworks/activate-studio/server-go/internal/jsonv"
)

// A chat's last turn follows the turns of its piko session that the chat
// does not keep (typed into piko in a terminal, or on the web), by the time
// piko gives. piko keeps no time on a message of the person's; each turn's
// end says when it ended (turnEnd.endedAt), in the session's history and on
// the feed's frame that ends it, a replayed one included. So:
//
//   - On the feed the chat's page follows, a message of the person's moves
//     the last turn to now as it passes (the page shows that turn, and reads
//     the list as it does), and the frame that ends a turn moves it to when
//     the turn ended. A page that comes back to the chat opens the feed from
//     the last frame it had, and the daemon replays what it missed: a turn
//     that ended before its message was seen is such a replay, and the time
//     its message gave is taken back for when it ended. A chat is never
//     moved to the time it was opened.
//   - Where the Studio reads the session anyway as the chat is opened (the
//     transcript passed to the page, read on its way; the session's detail),
//     the last turn becomes the end of the session's last turn.
//
// Only ever later than what the chat has, and never past now. piko's list
// of sessions has no such time (its updatedAt is when the session was last
// saved, which need not be a turn): it only says which sessions
// to look at for the list of chats (pwcodelook.go).

// replaySlack is how much earlier than its message was seen a turn's end
// may say it ended, a live one on a machine whose clock is behind, before
// it is taken as replayed.
var replaySlack = 2 * time.Second

// feedTurns is what one feed of a chat's session has moved the chat's last
// turn by: the messages it saw, by piko's turn. One goroutine uses it.
type feedTurns struct {
	m             *Module
	conv, session string
	said          map[string]feedSaid
}

// feedSaid is a message of the person's that moved the chat: when it was
// seen, the last turn before it and the one it gave.
type feedSaid struct {
	at        time.Time
	was, seen string
}

func newFeedTurns(m *Module, conv, session string) *feedTurns {
	return &feedTurns{m: m, conv: conv, session: session, said: map[string]feedSaid{}}
}

// frame takes one of the feed's frames as it passes to the page.
func (f *feedTurns) frame(s string) {
	if !strings.Contains(s, `"user_message"`) && !strings.Contains(s, `"turnEnd"`) {
		return
	}
	v, err := jsonv.DecodeString(s)
	if err != nil {
		return
	}
	turn := jsonv.String(jsonv.Path(v, "turnId"))
	// A frame with seq 0 is one the feed adds, never the session's.
	if seq, _ := jsonv.Num(jsonv.Path(v, "seq")); jsonv.String(jsonv.Path(v, "type")) == "user_message" && seq > 0 {
		was, seen := f.m.Conv.PikoTurnSeen(f.conv, f.session)
		if seen != "" && turn != "" {
			f.said[turn] = feedSaid{at: time.Now(), was: was, seen: seen}
		}
		return
	}
	ended, err := time.Parse(time.RFC3339Nano, jsonv.String(jsonv.Path(v, "turnEnd", "endedAt")))
	if err != nil {
		return
	}
	if said, ok := f.said[turn]; ok && turn != "" {
		delete(f.said, turn)
		if ended.Before(said.at.Add(-replaySlack)) {
			f.m.Conv.PikoTurnBack(f.conv, f.session, said.seen, said.was, ended)
			return
		}
	}
	f.m.Conv.PikoTurnAt(f.conv, f.session, ended)
}

// lastTurnEnd is when the last turn of a session's history (d, a read of
// the session, or a transcript's tail) ended, as its turn_end says; zero
// where none says it.
func lastTurnEnd(d any) time.Time {
	history := jsonv.Arr(jsonv.Path(d, "history"))
	for i := len(history) - 1; i >= 0; i-- {
		if jsonv.String(jsonv.Path(history[i], "kind")) != "turn_end" {
			continue
		}
		if at, err := time.Parse(time.RFC3339Nano, jsonv.String(jsonv.Path(history[i], "turnEnd", "endedAt"))); err == nil {
			return at
		}
	}
	return time.Time{}
}

// keepTurnEnd moves chat c's last turn to the end of its session's last
// turn, as d, a read of that session, says it: never to when it was read,
// and never back.
func (m *Module) keepTurnEnd(c *conversations.Conversation, d any) {
	if c == nil || c.PWCode == nil || c.PWCode.Session == "" {
		return
	}
	if at := lastTurnEnd(d); !at.IsZero() {
		m.pikoTurnAt(c.ID, c.PWCode.Session, at)
	}
}

// transcriptTurnEnd is a writer for a transcript as it is passed to the
// page ({"tail": {..., "history": [...]}, "older": [...]}, its tail first):
// from the tail it takes the end of the session's last turn for chat c,
// and then reads no further. It never holds the page up for long: once it
// has what it reads, or the transcript is not of that form, what is written
// to it is refused, and Close ends it.
func (m *Module) transcriptTurnEnd(c *conversations.Conversation) io.WriteCloser {
	pr, pw := io.Pipe()
	conv, session := c.ID, c.PWCode.Session
	go func() {
		defer pr.Close()
		dec := json.NewDecoder(pr)
		if t, err := dec.Token(); err != nil || t != json.Delim('{') {
			return
		}
		if k, err := dec.Token(); err != nil || k != "tail" {
			return
		}
		var tail struct {
			History []struct {
				Kind    string `json:"kind"`
				TurnEnd *struct {
					EndedAt time.Time `json:"endedAt"`
				} `json:"turnEnd"`
			} `json:"history"`
		}
		if dec.Decode(&tail) != nil {
			return
		}
		for i := len(tail.History) - 1; i >= 0; i-- {
			if h := tail.History[i]; h.Kind == "turn_end" && h.TurnEnd != nil && !h.TurnEnd.EndedAt.IsZero() {
				m.pikoTurnAt(conv, session, h.TurnEnd.EndedAt)
				return
			}
		}
	}()
	return pw
}
