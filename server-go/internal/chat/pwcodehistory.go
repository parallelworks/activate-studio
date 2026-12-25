package chat

import (
	"context"
	"crypto/sha256"
	"fmt"
	"strings"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/conversations"
	"github.com/parallelworks/activate-studio/server-go/internal/jsonv"
	"github.com/parallelworks/activate-studio/server-go/internal/pwcode"
)

// The Studio's copy of a piko chat is what its list, search, export and
// Save to the library read, what the Studio's engine is given when the chat
// goes on there, and all that is left of the chat when its session is gone.
// A turn may take more than the message it began with: one typed into its
// running reply (steered, read at its next step) or handed to it at once
// (Send now). Those reach the session by routes of their own, and the
// session's history has each. So the copy is filled from that history, in
// one place: when a turn of the chat's ends, and when the chat is opened.
//
// piko's history names no turn on a message of the person's or on a reply:
// each message has piko's id for it (messageId), and a turn's end is an
// item of its own (turn_end), or the error or the mark of a stop that ended
// it, which name the turn. So a turn is found there by piko's id for the
// message it began with, which its user_message event named and the chat
// keeps (PikoMessage), and it runs to its end. One whose end the history
// does not show (still running, or ended with no record of it) takes
// nothing: what follows may be another turn's.
//
// Only the turns the chat has are filled: a turn begun in a terminal or in
// piko on the web is not the chat's, as before. A message steered into one
// of the chat's turns from there is part of that turn, since the history
// does not say where it was typed.

// pikoTurn is a stretch of a session's history between two turns' ends:
// the person's messages in it, its last reply, and whether its end is
// there. A turn of the chat's begins at one of its messages (one steered
// into a turn that was stopped before its model read anything is kept by
// piko at the head of the next turn's).
type pikoTurn struct {
	// id is piko's id for the turn, where an item names it ("" mostly).
	id    string
	users []pikoSaid
	reply string
	ended bool
}

// pikoSaid is a message of the person's in a turn: the id the chat keeps it
// under, piko's id for it, and its text as the person wrote it.
type pikoSaid struct{ id, piko, text string }

// pikoTurns is a session's history by turn, in order. live is the turn the
// session is running ("" for none): the reply it is writing names it and
// does not end it.
func pikoTurns(session string, history []any, live string) []pikoTurn {
	var out []pikoTurn
	var cur *pikoTurn
	at := 0
	end := func(ended bool) {
		if cur != nil {
			cur.ended = ended
			for n := range cur.users {
				cur.users[n].id = pikoMessageID(session, cur.id, at, n, cur.users[n].piko)
			}
			out = append(out, *cur)
			cur = nil
		}
	}
	for i, x := range history {
		o := jsonv.Obj(x)
		if o == nil {
			continue
		}
		str := func(k string) string { return jsonv.String(jsonv.Path(o, k)) }
		tid := str("turnId")
		switch str("kind") {
		case "user":
			// A prompt a running turn has announced and not yet recorded
			// names its turn, which begins there.
			if tid != "" && cur != nil && cur.id != tid {
				end(false)
			}
			if cur == nil {
				cur, at = &pikoTurn{id: tid}, i
			}
			typed, _, _ := strings.Cut(str("text"), relayInstructionsHead)
			cur.users = append(cur.users, pikoSaid{piko: str("messageId"), text: typed})
		case "assistant":
			if tid != "" && tid != live {
				// The mark of a stop, which ends the turn it names.
				if cur != nil && cur.id == "" {
					cur.id = tid
				}
				end(true)
			} else if s := strings.TrimSpace(str("text")); s != "" && cur != nil {
				cur.reply = s
			}
		case "error":
			if tid != "" {
				if cur != nil && cur.id == "" {
					cur.id = tid
				}
				end(true)
			}
		case "turn_end":
			end(true)
		}
	}
	end(false)
	return out
}

// pikoMessageID is the id the chat keeps a message of a session's history
// under: by piko's own id for it, or where piko gives none, by its place
// (its turn, or where no item names that, the place in the history the
// stretch it is in begins, and its place there). The same message read
// again is the same message, and two that say the same are two.
func pikoMessageID(session, turn string, at, n int, piko string) string {
	if pwcode.IsRouteID(piko) {
		return "pwm-" + piko
	}
	if turn == "" {
		turn = fmt.Sprintf("@%d", at)
	}
	b := sha256.Sum256(fmt.Appendf(nil, "%s\x00%s\x00%d", session, turn, n))
	return fmt.Sprintf("pwm-%x", b[:12])
}

// ownTurn is a turn of the chat's that is ending: piko's id for it, the
// chat's message it began with, and piko's id for that message ("" where
// its user_message event was not heard).
type ownTurn struct{ id, first, piko string }

// fillFromHistory keeps in the chat what its turns took that it lacks, from
// the session's history. live is the turn the session is running ("" for
// none). own is a turn of the chat's that is ending (nil for none), which
// the chat may not know by piko's id yet; the answer is the last of that
// turn's messages, for its reply to follow ("" where there is none to
// follow, or the history does not show the turn's end).
//
// A turn is found by piko's id for the message it began with. A chat
// written before that id was kept (v1.236 and before) has its turns found
// in order, each only where the message it began with is in what piko was
// sent, as one message of the stretch and no other, and its reply is the
// one piko gave; one that cannot be found so is left as it is.
func (m *Module) fillFromHistory(convID, session string, history []any, live string, own *ownTurn) string {
	from := 0
	turns := pikoTurns(session, history, live)
	lastEnded := -1
	for k, tn := range turns {
		if tn.ended {
			lastEnded = k
		}
	}
	// The chat as it is before the read: each turn is found in it, and
	// all are kept with one write. What a turn adds is not where another
	// turn begins (pikoBegun and beganTurn pass it by).
	c := m.Conv.Get(convID)
	if c == nil {
		return ""
	}
	var fills []conversations.PikoFill
	mine := -1
	for k, tn := range turns {
		if !tn.ended || len(tn.users) == 0 {
			continue
		}
		start, at := -1, -1
		first := ""
		for n, u := range tn.users {
			if u.piko == "" {
				continue
			}
			if i := pikoBegun(c, u.piko); i >= 0 {
				start, first, at = n, c.Messages[i].ID, i
				break
			}
			if own != nil && own.piko == u.piko {
				start, first, at = n, own.first, indexOfMessage(c, own.first)
				break
			}
		}
		// The turn ending, its first message's id not heard: the last turn
		// that ended, where that message is one of its own and no other.
		if start < 0 && own != nil && own.piko == "" && k == lastEnded && (tn.id == "" || tn.id == own.id) {
			if i := indexOfMessage(c, own.first); i >= 0 {
				if n := onlyOne(tn, c.Messages[i].Text()); n >= 0 {
					start, first, at = n, own.first, i
				}
			}
		}
		if start < 0 {
			at, start = beganTurn(c, tn, from)
			if at < 0 {
				continue
			}
			first = c.Messages[at].ID
		}
		if at >= 0 {
			from = at + 1
		}
		var add []conversations.Message
		for _, u := range tn.users[start+1:] {
			add = append(add, conversations.Message{ID: u.id, Content: sp(u.text)})
		}
		mark := conversations.PikoMark{Turn: tn.id, Message: tn.users[start].piko}
		if own != nil && first == own.first {
			if own.id != "" {
				mark.Turn = own.id
			}
			mine = len(fills)
		}
		fills = append(fills, conversations.PikoFill{First: first, Mark: mark, Add: add})
	}
	filled := m.Conv.FillPikoTurns(convID, fills)
	if mine < 0 || !filled[mine].OK {
		return ""
	}
	return filled[mine].Last
}

// pikoBegun is where the chat has the message of the person's a turn began
// with, by piko's id for it; -1 where it has none.
func pikoBegun(c *conversations.Conversation, piko string) int {
	for i := range c.Messages {
		if c.Messages[i].Role == "user" && c.Messages[i].PikoMessage == piko {
			return i
		}
	}
	return -1
}

func indexOfMessage(c *conversations.Conversation, id string) int {
	for i := range c.Messages {
		if c.Messages[i].ID == id {
			return i
		}
	}
	return -1
}

// onlyOne is the place in tn of the one message of the person's that has
// said in it (what piko was sent may have more before or after the
// person's words); -1 where none or more than one has.
func onlyOne(tn pikoTurn, said string) int {
	said = strings.TrimSpace(said)
	if said == "" {
		return -1
	}
	found := -1
	for n, u := range tn.users {
		if strings.Contains(u.text, said) {
			if found >= 0 {
				return -1
			}
			found = n
		}
	}
	return found
}

// beganTurn is where, from from on, the chat has the message turn tn began
// with, among those not known by piko's id: one whose words are in what
// piko was sent, as one message of tn and no other, and whose reply ends
// as the turn's last reply does. It answers that message's place in the
// chat and in tn, -1 and -1 where it has none.
func beganTurn(c *conversations.Conversation, tn pikoTurn, from int) (int, int) {
	if tn.reply == "" {
		return -1, -1
	}
	for i := from; i < len(c.Messages); i++ {
		msg := c.Messages[i]
		if msg.Role != "user" || msg.PikoMessage != "" || msg.Unsent || strings.HasPrefix(msg.ID, "note-") || strings.HasPrefix(msg.ID, "pwm-") {
			continue
		}
		n := onlyOne(tn, msg.Text())
		if n < 0 {
			continue
		}
		for _, r := range c.Messages {
			if r.Role == "assistant" && r.ParentID != nil && *r.ParentID == msg.ID && strings.HasSuffix(strings.TrimSpace(r.Text()), tn.reply) {
				return i, n
			}
		}
	}
	return -1, -1
}

// fillOwnTurn fills the chat with what turn t took, from its session's
// history, as the turn ends: the message its reply follows, nil to follow
// the one the turn began with.
func (m *Module) fillOwnTurn(t *pwTurn) *string {
	client := t.client
	if client == nil {
		client = t.reads
	}
	if t.id == "" || t.parent == nil || client == nil || t.convID == "" || t.link == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), historyRead)
	defer cancel()
	own := &ownTurn{id: t.id, first: *t.parent, piko: t.pikoMsg}
	// The turn's end is in its history as it ends; read once more where it
	// is not yet.
	for try := 0; ; try++ {
		d, err := pwcode.GetSession(ctx, client, t.link.Session)
		if err != nil {
			m.A.Log.Info("piko chat: the session's history was not read for the turn's messages", "conversation", t.convID, "session", t.link.Session, "err", err)
			return nil
		}
		if last := m.fillFromHistory(t.convID, t.link.Session, jsonv.Arr(jsonv.Path(d, "history")), runningTurn(d), own); last != "" {
			return &last
		}
		if try > 0 || own.piko == "" || endShown(t.link.Session, d, own.piko) {
			return nil
		}
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(historyAgain):
		}
	}
}

// historyAgain is how long a turn's end waits to read its session's
// history again, where the turn's end was not in it yet.
const historyAgain = 500 * time.Millisecond

// runningTurn is the turn a session (as GetSession reads it) is running, ""
// for none.
func runningTurn(d any) string {
	if jsonv.String(jsonv.Path(d, "status")) != "running" {
		return ""
	}
	return jsonv.String(jsonv.Path(d, "turnId"))
}

// endShown: the session's history shows the end of the turn that began
// with piko's message piko, or does not have that message at all.
func endShown(session string, d any, piko string) bool {
	for _, tn := range pikoTurns(session, jsonv.Arr(jsonv.Path(d, "history")), runningTurn(d)) {
		for _, u := range tn.users {
			if u.piko == piko {
				return tn.ended
			}
		}
	}
	return true
}

// historyRead is how long a turn's end waits for its session's history.
const historyRead = 10 * time.Second

// filledAgain is how soon a chat opened again is filled again.
const filledAgain = time.Minute

// fillOnOpen fills a chat from its session as the chat is opened (detail
// is the session as its view reads it), past the request, at most once a
// minute for each chat and session.
func (m *Module) fillOnOpen(c *conversations.Conversation, detail any) {
	if c == nil || c.ID == "" || c.PWCode == nil || c.PWCode.Session == "" {
		return
	}
	history := jsonv.Arr(jsonv.Path(detail, "history"))
	if len(history) == 0 {
		return
	}
	convID, session := c.ID, c.PWCode.Session
	done, ok := m.startFill(convID, session)
	if !ok {
		return
	}
	live := runningTurn(detail)
	m.pw.bg.Go(func() {
		defer done(true)
		m.fillFromHistory(convID, session, history, live, nil)
	})
}

// fillOnTranscript fills a chat from its session as its view reads the
// transcript, which is how the page opens a chat: the session is read past
// the request (historyRead at most), at most once a minute for each chat
// and session. A read that fails fills nothing and does not count: the
// next opening tries again.
func (m *Module) fillOnTranscript(c *conversations.Conversation, client pwcode.Client) {
	if c == nil || c.ID == "" || c.PWCode == nil || c.PWCode.Session == "" || client == nil {
		return
	}
	convID, session := c.ID, c.PWCode.Session
	done, ok := m.startFill(convID, session)
	if !ok {
		return
	}
	m.pw.bg.Go(func() {
		ctx, cancel := context.WithTimeout(context.Background(), historyRead)
		defer cancel()
		d, err := pwcode.GetSession(ctx, client, session)
		if err != nil {
			done(false)
			m.A.Log.Info("piko chat: the session was not read to fill the chat as it was opened", "conversation", convID, "session", session, "err", err)
			return
		}
		defer done(true)
		m.fillFromHistory(convID, session, jsonv.Arr(jsonv.Path(d, "history")), runningTurn(d), nil)
	})
}

// startFill claims the fill of a chat as it is opened: false where it was
// filled from that session less than a minute ago, or a fill is on its
// way. done ends the fill; counted false, the minute is not counted.
func (m *Module) startFill(convID, session string) (done func(counted bool), ok bool) {
	key := convID + "\x00" + session
	m.pw.mu.Lock()
	defer m.pw.mu.Unlock()
	if at, ok := m.pw.filled[key]; ok && time.Since(at) < filledAgain {
		return nil, false
	}
	if _, on := m.pw.filling[convID]; on {
		return nil, false
	}
	if m.pw.filled == nil {
		m.pw.filled = map[string]time.Time{}
	}
	if m.pw.filling == nil {
		m.pw.filling = map[string]chan struct{}{}
	}
	m.pw.filled[key] = time.Now()
	ch := make(chan struct{})
	m.pw.filling[convID] = ch
	return func(counted bool) {
		m.pw.mu.Lock()
		defer m.pw.mu.Unlock()
		if !counted {
			delete(m.pw.filled, key)
		}
		delete(m.pw.filling, convID)
		close(ch)
	}, true
}

// fillWait is how long a save of a chat waits for its fill on its way.
const fillWait = 5 * time.Second

// awaitFill waits for a fill of the chat on its way, fillWait at most: a
// chat saved as soon as it is opened is saved with what it lacked.
func (m *Module) awaitFill(convID string) {
	m.pw.mu.Lock()
	ch := m.pw.filling[convID]
	m.pw.mu.Unlock()
	if ch == nil {
		return
	}
	select {
	case <-ch:
	case <-time.After(fillWait):
	}
}
