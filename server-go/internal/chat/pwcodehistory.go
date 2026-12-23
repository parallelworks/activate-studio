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
// session's history has each, with its turn's id. So the copy is filled
// from that history, in one place: when a turn of the chat's ends, and when
// the chat is opened.
//
// Only the turns the chat has are filled: a turn begun in a terminal or in
// piko on the web is not the chat's, as before. A message steered into one
// of the chat's turns from there is part of that turn, since the history
// does not say where it was typed.

// pikoTurn is one turn of a session's history: the person's messages in
// it, the first the one it began with, and its last reply.
type pikoTurn struct {
	id    string
	users []pikoSaid
	reply string
}

// pikoSaid is a message of the person's in a turn: the id the chat keeps it
// under, and its text as the person wrote it.
type pikoSaid struct{ id, text string }

// pikoTurns is a session's history by turn, in order.
func pikoTurns(session string, history []any) []pikoTurn {
	var out []pikoTurn
	at := map[string]int{}
	for _, x := range history {
		o := jsonv.Obj(x)
		if o == nil {
			continue
		}
		str := func(k string) string { return jsonv.String(jsonv.Path(o, k)) }
		tid := str("turnId")
		if tid == "" {
			continue
		}
		k, ok := at[tid]
		if !ok {
			k = len(out)
			at[tid] = k
			out = append(out, pikoTurn{id: tid})
		}
		switch str("kind") {
		case "user":
			typed, _, _ := strings.Cut(str("text"), relayInstructionsHead)
			out[k].users = append(out[k].users, pikoSaid{id: pikoMessageID(session, tid, len(out[k].users), str("messageId")), text: typed})
		case "assistant":
			if s := strings.TrimSpace(str("text")); s != "" {
				out[k].reply = s
			}
		}
	}
	return out
}

// pikoMessageID is the id the chat keeps a message of a session's history
// under: by piko's own id for it, or where piko gives none, by its place
// in its turn. The same message read again is the same message, and two
// that say the same are two.
func pikoMessageID(session, turn string, n int, piko string) string {
	if pwcode.IsRouteID(piko) {
		return "pwm-" + piko
	}
	b := sha256.Sum256(fmt.Appendf(nil, "%s\x00%s\x00%d", session, turn, n))
	return fmt.Sprintf("pwm-%x", b[:12])
}

// fillFromHistory keeps in the chat what its turns took that it lacks, from
// the session's history. ownTurn and ownFirst are a turn that is ending and
// the message it began with, which the chat may not know as that turn's
// yet; the answer is the last of that turn's messages, for its reply to
// follow ("" where there is none to follow).
//
// The chat's turns are found by the piko turn they are marked with. A chat
// written before they were marked has its turns found in order, each only
// where the message it began with is in what piko was sent and its reply is
// the one piko gave; one that cannot be found so is left as it is.
func (m *Module) fillFromHistory(convID, session string, history []any, ownTurn, ownFirst string) string {
	last := ""
	from := 0
	for _, tn := range pikoTurns(session, history) {
		if len(tn.users) == 0 {
			continue
		}
		c := m.Conv.Get(convID)
		if c == nil {
			return last
		}
		first, at := "", -1
		for i, msg := range c.Messages {
			if msg.Role == "user" && msg.PikoTurn == tn.id {
				first, at = msg.ID, i
				break
			}
		}
		if first == "" && tn.id == ownTurn {
			first = ownFirst
			at = indexOfMessage(c, first)
		}
		if first == "" {
			at = beganTurn(c, tn, from)
			if at < 0 {
				continue
			}
			first = c.Messages[at].ID
		}
		if at >= 0 {
			from = at + 1
		}
		var add []conversations.Message
		for _, u := range tn.users[1:] {
			add = append(add, conversations.Message{ID: u.id, Content: sp(u.text)})
		}
		if l, ok := m.Conv.FillPikoTurn(convID, first, tn.id, add); ok && tn.id == ownTurn {
			last = l
		}
	}
	return last
}

func indexOfMessage(c *conversations.Conversation, id string) int {
	for i := range c.Messages {
		if c.Messages[i].ID == id {
			return i
		}
	}
	return -1
}

// beganTurn is where, from from on, the chat has the message turn tn began
// with, among the messages no turn is marked on: one whose words are in
// what piko was sent and whose reply ends as the turn's last reply does.
// -1 where it has none.
func beganTurn(c *conversations.Conversation, tn pikoTurn, from int) int {
	if tn.reply == "" {
		return -1
	}
	for i := from; i < len(c.Messages); i++ {
		msg := c.Messages[i]
		said := strings.TrimSpace(msg.Text())
		if msg.Role != "user" || msg.PikoTurn != "" || msg.Unsent || strings.HasPrefix(msg.ID, "note-") || said == "" || !strings.Contains(tn.users[0].text, said) {
			continue
		}
		for _, r := range c.Messages {
			if r.Role == "assistant" && r.ParentID != nil && *r.ParentID == msg.ID && strings.HasSuffix(strings.TrimSpace(r.Text()), tn.reply) {
				return i
			}
		}
	}
	return -1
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
	d, err := pwcode.GetSession(ctx, client, t.link.Session)
	if err != nil {
		m.A.Log.Info("piko chat: the session's history was not read for the turn's messages", "conversation", t.convID, "session", t.link.Session, "err", err)
		return nil
	}
	if last := m.fillFromHistory(t.convID, t.link.Session, jsonv.Arr(jsonv.Path(d, "history")), t.id, *t.parent); last != "" {
		return &last
	}
	return nil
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
	key := convID + "\x00" + session
	m.pw.mu.Lock()
	if at, ok := m.pw.filled[key]; ok && time.Since(at) < filledAgain {
		m.pw.mu.Unlock()
		return
	}
	if m.pw.filled == nil {
		m.pw.filled = map[string]time.Time{}
	}
	m.pw.filled[key] = time.Now()
	m.pw.mu.Unlock()
	m.pw.bg.Go(func() { m.fillFromHistory(convID, session, history, "", "") })
}
