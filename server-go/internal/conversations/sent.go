package conversations

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"
)

// Sent is a message of the person's that a turn brings before its own:
// one sent while a new chat was made or a reply was written, which the
// page holds and sends with the next turn, after the reply.
type Sent struct {
	// ID is the page's id for it, "" from a page that does not send one.
	ID string
	// ParentID is the message it follows, when HasParent.
	ParentID  *string
	HasParent bool
	Content   string
	// Attachments are as the page shows them, nil for none.
	Attachments json.RawMessage
}

// RecordSent keeps the messages a turn brings before its own message, in
// their order, each once. A page that names them has each kept under its
// id, after the message it names; one the chat holds is left as it is,
// and so is a message without an id there: that is the chat's history,
// which the page sends with every turn. An id not of the form the page
// makes is not taken: the message is kept under an id of the turn's, and
// a parent the chat does not hold is not either: it follows the message
// before it.
//
// An older page names none of them, and names the last of them as the
// parent of the turn's own message, which the chat then does not hold.
// Only then are they read by their order: those that begin the chat's
// last messages of the person's are the chat's, and the rest are kept
// under ids of the turn's own (so that a turn sent again keeps none of
// them twice), each after the one before, the first after the chat's last
// message. The answer is then the last of them, for the turn's own to
// follow, or for a Retry, which sends the failed message again after the
// others, the one that message follows.
//
// afterReply is that the request has a message not the person's before
// them (the page had the chat's last reply).
//
// It answers the ids of those it kept, and the parent for the turn's own
// message.
func (s *Store) RecordSent(conversationID, ownID, ownContent string, parentID *string, sent []Sent, afterReply bool, owner string) (kept []string, ownParent *string) {
	if conversationID == "" || len(sent) == 0 {
		return nil, parentID
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	now := iso(s.now())
	c := s.ownedChat(conversationID, owner, now)
	// One the chat kept as not sent from its queue, sent now after all.
	dropped := false
	for _, m := range sent {
		n := len(c.Messages)
		parentID = dropQueued(c, m.Content, m.Attachments)(parentID)
		dropped = dropped || len(c.Messages) < n
	}
	has := func(id string) bool {
		return slices.ContainsFunc(c.Messages, func(m Message) bool { return m.ID == id })
	}
	keep := func(id string, parent *string, m Sent) {
		c.Messages = append(c.Messages, Message{ID: id, Role: "user", Content: strp(m.Content), ParentID: afterNotes(c, parent), Timestamp: now, Attachments: m.Attachments})
		c.ActiveBranchID = strp(id)
		kept = append(kept, id)
	}
	defer func() {
		if len(kept) > 0 || dropped {
			c.UpdatedAt = now
			if len(kept) > 0 {
				c.turned(now)
			}
			s.persist()
		}
	}()
	if slices.ContainsFunc(sent, func(m Sent) bool { return m.ID != "" }) {
		// The first follows the chat's last message unless it names one.
		var before *string
		if last := deref(c.ActiveBranchID); last != "" && last != ownID {
			before = strp(last)
		}
		for i, m := range sent {
			if m.ID == "" {
				continue
			}
			id := m.ID
			if !pageID.MatchString(id) {
				id = sentID(conversationID, ownID, i)
			}
			if !has(id) {
				parent := before
				if m.HasParent && (m.ParentID == nil || has(*m.ParentID)) {
					parent = m.ParentID
				}
				keep(id, parent, m)
			}
			before = strp(id)
		}
		return kept, parentID
	}
	if parentID == nil || *parentID == "" || has(*parentID) {
		return nil, parentID
	}
	at := func(id string) int { return slices.IndexFunc(c.Messages, func(m Message) bool { return m.ID == id }) }
	// The chat's last message (before the turn's own, sent again), and the
	// person's messages that end at it.
	last := deref(c.ActiveBranchID)
	if i := at(last); i >= 0 && last == ownID {
		last = deref(c.Messages[i].ParentID)
	}
	// A page that had not the last reply yet (one piko's session view
	// sent) sends the message it answered again, with nothing before it.
	from := last
	if i := at(last); i >= 0 && c.Messages[i].Role == "assistant" && !afterReply {
		from = deref(c.Messages[i].ParentID)
	}
	var theirs []Message
	for id, n := from, 0; id != "" && n <= len(c.Messages); n++ {
		i := at(id)
		if i < 0 || c.Messages[i].Role != "user" || strings.HasPrefix(id, "note-") {
			break
		}
		theirs = append([]Message{c.Messages[i]}, theirs...)
		id = deref(c.Messages[i].ParentID)
	}
	ids := make([]string, len(sent))
	held := 0
	if len(theirs) <= len(sent) && slices.EqualFunc(theirs, sent[:len(theirs)], func(t Message, m Sent) bool { return t.Text() == m.Content }) {
		held = len(theirs)
		for i, t := range theirs {
			ids[i] = t.ID
		}
	}
	var before *string
	if last != "" {
		before = strp(last)
	}
	for i := held; i < len(sent); i++ {
		id := sentID(conversationID, ownID, i-held)
		if !has(id) {
			keep(id, before, sent[i])
		}
		before, ids[i] = strp(id), id
	}
	// The turn's own follows the last of them, but a Retry sends a message
	// the chat has again, after the others: as the one it follows.
	n := len(sent) - 1
	if n < held && sent[n].Content == ownContent {
		return kept, theirs[n].ParentID
	}
	return kept, strp(ids[n])
}

// pageID is the form of the ids the page makes for messages
// (crypto.randomUUID): a message named otherwise is kept under an id of
// the turn's.
var pageID = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)

// sentID is the id of the i-th message an older page sent before the
// turn's own message own, the same each time the turn is sent.
func sentID(conversationID, own string, i int) string {
	b := sha256.Sum256(fmt.Appendf(nil, "%s\x00%s\x00%d", conversationID, own, i))
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

// GoesWith is the person's messages that go with the turn's own message
// own to an engine that is sent one message a turn: from the message it
// follows back, each kept with this turn (kept), up to the first that is
// not. A message that did not reach the engine goes again only with a
// Retry of the turn it was in: the turn's own is then a copy of that
// turn's failed own message, after the same message, and the messages
// that turn carried go with it. A message typed after a failed one follows
// it, and goes alone. Oldest first.
func (s *Store) GoesWith(conversationID, own string, kept []string) []Message {
	s.mu.Lock()
	defer s.mu.Unlock()
	c := s.find(conversationID)
	if c == nil {
		return nil
	}
	at := func(id string) int { return slices.IndexFunc(c.Messages, func(m Message) bool { return m.ID == id }) }
	i := at(own)
	if i < 0 {
		return nil
	}
	mine := c.Messages[i]
	retried := ""
	for _, m := range c.Messages {
		if m.Role == "user" && m.Unsent && m.ID != own && deref(m.ParentID) == deref(mine.ParentID) && unsentIn(m) == m.ID && m.Text() == mine.Text() {
			retried = m.ID
		}
	}
	var out []Message
	for p, n := deref(mine.ParentID), 0; p != "" && n <= len(c.Messages); n++ {
		j := at(p)
		if j < 0 {
			break
		}
		m := c.Messages[j]
		if m.Role != "user" || !(slices.Contains(kept, m.ID) || retried != "" && m.Unsent && unsentIn(m) == retried) {
			break
		}
		out = append([]Message{m}, out...)
		p = deref(m.ParentID)
	}
	return out
}

// unsentIn is the turn an Unsent message was in: its own id when that was
// not kept (a message marked before the turn was).
func unsentIn(m Message) string {
	if m.UnsentIn != "" {
		return m.UnsentIn
	}
	return m.ID
}

func deref(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

// Texts is the content of the conversation's messages ids names, in that
// order.
func (s *Store) Texts(conversationID string, ids []string) []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	c := s.find(conversationID)
	if c == nil {
		return nil
	}
	var out []string
	for _, id := range ids {
		if i := slices.IndexFunc(c.Messages, func(m Message) bool { return m.ID == id }); i >= 0 {
			out = append(out, c.Messages[i].Text())
		}
	}
	return out
}

// SentAgain clears Unsent on the messages ids names, which go again with a
// turn now: as RecordUserTurn does for the turn's own.
func (s *Store) SentAgain(conversationID string, ids []string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	c := s.find(conversationID)
	if c == nil {
		return
	}
	changed := false
	for i := range c.Messages {
		if m := &c.Messages[i]; m.Unsent && slices.Contains(ids, m.ID) {
			m.Unsent, m.UnsentIn, m.Dismissed, m.Refused, m.RefusedInstall, m.Queued, changed = false, "", false, "", false, false, true
		}
	}
	if changed {
		s.persist()
	}
}
