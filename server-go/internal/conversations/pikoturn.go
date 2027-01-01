package conversations

import (
	"slices"
	"time"
)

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
	r := s.FillPikoTurns(conversationID, []PikoFill{{First: first, Mark: mark, Add: add}})
	return r[0].Last, r[0].OK
}

// PikoFill is one turn for FillPikoTurns: the message it began with, what
// it is marked with, and the messages it took after that one.
type PikoFill struct {
	First string
	Mark  PikoMark
	Add   []Message
}

// PikoFilled is FillPikoTurn's answer for one turn of FillPikoTurns.
type PikoFilled struct {
	Last string
	OK   bool
}

// FillPikoTurns is FillPikoTurn for each of a read's turns, in order, with
// the chats written once for them all.
func (s *Store) FillPikoTurns(conversationID string, fills []PikoFill) []PikoFilled {
	return s.FillPikoChat(conversationID, "", fills)
}

// FillPikoChat is FillPikoTurns for a read of session that found every
// turn ended ("" for one that did not): the chat is marked filled from it
// as well (PWCodeLink.Filled), in the same write.
func (s *Store) FillPikoChat(conversationID, session string, fills []PikoFill) []PikoFilled {
	out := make([]PikoFilled, len(fills))
	if conversationID == "" || (len(fills) == 0 && session == "") {
		return out
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	c := s.find(conversationID)
	if c == nil {
		return out
	}
	now := iso(s.now())
	changed := false
	for k, f := range fills {
		last, ok, ch := fillPikoTurn(c, now, f)
		out[k] = PikoFilled{last, ok}
		changed = changed || ch
	}
	if changed {
		c.UpdatedAt = now
	}
	marked := false
	if session != "" && c.PWCode != nil && c.PWCode.Session == session {
		if tip := c.pikoTip(); tip != "" && !c.PikoFilled() {
			l := c.PWCode.clone()
			l.MarkFilled(tip)
			c.PWCode, marked = l, true
		}
	}
	if changed || marked {
		s.persist()
	}
	return out
}

// fillPikoTurn is one turn of FillPikoTurns, in c: the last of the turn's
// messages, whether first is the turn's, and whether c changed.
func fillPikoTurn(c *Conversation, now string, f PikoFill) (string, bool, bool) {
	first, mark, add := f.First, f.Mark, f.Add
	if first == "" || (mark.Turn == "" && mark.Message == "") {
		return "", false, false
	}
	at := func(id string) int { return slices.IndexFunc(c.Messages, func(m Message) bool { return m.ID == id }) }
	i := at(first)
	if i < 0 || c.Messages[i].Role != "user" || !mark.fits(c.Messages[i]) {
		return "", false, false
	}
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
		c.turned(a.Timestamp)
		if c.ActiveBranchID != nil && *c.ActiveBranchID == cur {
			c.ActiveBranchID = strp(a.ID)
		}
		cur, changed = a.ID, true
	}
	return cur, true, changed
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

// PikoTurnSeen moves the chat's last turn to now, where the chat is still
// on session: its session took a message the chat does not keep (typed
// into piko in a terminal or on the web), seen on the feed of the session
// that the chat's page follows. The page shows that turn, so the list says
// it too. Nothing else of the chat changes, and a later last turn stays.
// It answers the last turn the chat had and the one it has now, "" for
// the second where nothing moved.
func (s *Store) PikoTurnSeen(conversationID, session string) (was, now string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	c := s.find(conversationID)
	if c == nil || c.PWCode == nil || session == "" || c.PWCode.Session != session {
		return "", ""
	}
	was = c.LastTurnAt
	c.turned(iso(s.now()))
	if c.LastTurnAt == was {
		return was, ""
	}
	s.persist()
	return was, c.LastTurnAt
}

// PikoTurnBack takes back a last turn PikoTurnSeen gave (seen) for a
// message the feed replayed, whose turn had ended before it was seen: the
// chat's last turn becomes the later of the one it had before (was) and
// when that turn ended. Where the chat's last turn is no longer seen, it
// is left as it is.
func (s *Store) PikoTurnBack(conversationID, session, seen, was string, ended time.Time) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	c := s.find(conversationID)
	if c == nil || c.PWCode == nil || session == "" || c.PWCode.Session != session || seen == "" || c.LastTurnAt != seen {
		return false
	}
	c.LastTurnAt = was
	if !ended.IsZero() {
		if now := s.now(); ended.After(now) {
			ended = now
		}
		c.turned(iso(ended))
	}
	s.persist()
	return true
}

// PikoTurnAt moves the chat's last turn to at, where the chat is still on
// session and at is later than the last turn it has: a turn of its session
// that ended then, which the chat does not keep (one typed into piko in a
// terminal while the Studio was closed), as a read of the session says it.
// A time to come (another machine's clock ahead of this one's) is taken as
// now. Nothing else of the chat changes.
func (s *Store) PikoTurnAt(conversationID, session string, at time.Time) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	c := s.find(conversationID)
	if c == nil || c.PWCode == nil || session == "" || c.PWCode.Session != session || at.IsZero() {
		return false
	}
	if now := s.now(); at.After(now) {
		at = now
	}
	was := c.LastTurnAt
	c.turned(iso(at))
	if c.LastTurnAt == was {
		return false
	}
	s.persist()
	return true
}
