package conversations

import "slices"

// FillPikoTurn keeps the messages of the person's that a piko turn took
// after the one it began with (first): steered into it while its reply was
// written, or handed to it at once (Send now). The session's history has
// them; the chat had only first. Each goes after the one before it, first
// first, in the order given, and once: one the chat holds under its id is
// left as it is. What followed the message it goes after (the reply, or
// what waits behind the turn) follows it instead, so the reply comes after
// them all, as the session had it.
//
// first is marked with the turn (mark): piko's id for the turn, where it is
// known, and piko's id for first, by which a later read of the history
// finds the turn. A first marked with another turn or another message is
// not this turn's: nothing is kept. It answers the last of the turn's
// messages, for the reply to follow, and false where first is not in the
// chat or not the turn's.
func (s *Store) FillPikoTurn(conversationID, first string, mark PikoMark, add []Message) (string, bool) {
	if conversationID == "" || first == "" || (mark.Turn == "" && mark.Message == "") {
		return "", false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	c := s.find(conversationID)
	if c == nil {
		return "", false
	}
	at := func(id string) int { return slices.IndexFunc(c.Messages, func(m Message) bool { return m.ID == id }) }
	i := at(first)
	if i < 0 || c.Messages[i].Role != "user" || !mark.fits(c.Messages[i]) {
		return "", false
	}
	now := iso(s.now())
	changed := false
	// A message that waited behind another turn is after that turn's reply
	// in the chat, as RecordReply puts it: so it is before what it brings.
	if p := c.Messages[i].ParentID; len(add) > 0 && p != nil && at(*p) > i {
		f := c.Messages[i]
		c.Messages = append(slices.Delete(c.Messages, i, i+1), f)
		changed = true
	}
	i = at(first)
	changed = mark.on(&c.Messages[i]) || changed
	turn := c.Messages[i].PikoTurn
	cur := first
	for _, a := range add {
		if a.ID == "" {
			continue
		}
		if at(a.ID) >= 0 {
			cur = a.ID
			continue
		}
		a.Role, a.ParentID, a.PikoTurn = "user", strp(cur), turn
		if a.Timestamp == "" {
			a.Timestamp = now
		}
		for k := range c.Messages {
			if p := c.Messages[k].ParentID; p != nil && *p == cur {
				c.Messages[k].ParentID = strp(a.ID)
			}
		}
		c.Messages = slices.Insert(c.Messages, at(cur)+1, a)
		if c.ActiveBranchID != nil && *c.ActiveBranchID == cur {
			c.ActiveBranchID = strp(a.ID)
		}
		cur, changed = a.ID, true
	}
	if changed {
		c.UpdatedAt = now
		s.persist()
	}
	return cur, true
}

// PikoMark names the piko turn a message of the person's began: piko's id
// for the turn and piko's id for the message, either "" where it is not
// known.
type PikoMark struct{ Turn, Message string }

// fits: m may be the message the turn began with, by what it is marked
// with.
func (k PikoMark) fits(m Message) bool {
	return (m.PikoTurn == "" || k.Turn == "" || m.PikoTurn == k.Turn) && (m.PikoMessage == "" || k.Message == "" || m.PikoMessage == k.Message)
}

// on marks m with what it is not marked with yet; true where it changed.
func (k PikoMark) on(m *Message) bool {
	changed := false
	if m.PikoTurn == "" && k.Turn != "" {
		m.PikoTurn, changed = k.Turn, true
	}
	if m.PikoMessage == "" && k.Message != "" {
		m.PikoMessage, changed = k.Message, true
	}
	return changed
}

// MarkPikoTurn marks the message of the person's msgID as the one the
// piko turn mark began with, as the turn begins: a later read of the
// session's history finds the turn by it. A message marked already is
// left as it is.
func (s *Store) MarkPikoTurn(conversationID, msgID string, mark PikoMark) {
	s.mu.Lock()
	defer s.mu.Unlock()
	c := s.find(conversationID)
	if c == nil {
		return
	}
	i := slices.IndexFunc(c.Messages, func(m Message) bool { return m.ID == msgID })
	if i < 0 || c.Messages[i].Role != "user" || !mark.fits(c.Messages[i]) || !mark.on(&c.Messages[i]) {
		return
	}
	s.persist()
}
