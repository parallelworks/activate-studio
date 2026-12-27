package conversations

import (
	"slices"
	"strings"
)

// A piko reply the chat never got: the Studio was not following the turn
// as it ended (its window closed, or the server stopped), and piko finished
// it in its own session. A later read of that session keeps it here, under
// the message it answers, found by piko's own id for that message.

// RecoveredPrefix begins the id of a reply kept from a session's history
// after its turn ended, rather than as the Studio followed it.
const RecoveredPrefix = "pwr-"

// IsRecoveredReply: id is a reply kept from a session's history after its
// turn ended (KeepPikoReplies).
func IsRecoveredReply(id string) bool { return strings.HasPrefix(id, RecoveredPrefix) }

// PikoKept is a reply KeepPikoReplies keeps: the chat's message it
// answers (To), piko's id for that message (Piko), and the reply, whose
// ID is RecoveredPrefix and what names it.
type PikoKept struct {
	To, Piko string
	Reply    Message
}

// KeepPikoReplies keeps each reply of session's that the chat lacks, in
// order, and answers how many it kept. A reply is kept only where the chat
// still runs in session, its message is there, is the person's, is marked
// with piko's id (PikoMessage, or the id a steered message is kept under),
// is in the thread the chat shows and not Unsent, and has no reply yet; a
// reply the chat holds under its id is not kept again. What followed the
// message follows the reply instead, and the thread ends at the reply only
// where it ended at the message. A chat marked filled as of its last
// message stays so as of the reply that follows it.
func (s *Store) KeepPikoReplies(conversationID, session string, replies []PikoKept) int {
	if conversationID == "" || session == "" || len(replies) == 0 {
		return 0
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	c := s.find(conversationID)
	if c == nil || c.PWCode == nil || c.PWCode.Session != session {
		return 0
	}
	tip := c.pikoTip()
	filled := c.PikoFilled()
	ids, answered, shown := map[string]int{}, map[string]bool{}, c.shown()
	for i, m := range c.Messages {
		ids[m.ID] = i
		if m.Role == "assistant" && m.ParentID != nil {
			answered[*m.ParentID] = true
		}
	}
	// after is the reply kept under each message, by the message's id.
	after := map[string]Message{}
	for _, r := range replies {
		if !IsRecoveredReply(r.Reply.ID) || r.To == "" || r.Piko == "" {
			continue
		}
		i, ok := ids[r.To]
		if _, dup := ids[r.Reply.ID]; dup || !ok || answered[r.To] || !shown[r.To] {
			continue
		}
		to := c.Messages[i]
		if to.Role != "user" || to.Unsent || (to.PikoMessage != r.Piko && to.ID != "pwm-"+r.Piko) {
			continue
		}
		reply := r.Reply
		reply.Role, reply.ParentID = "assistant", strp(to.ID)
		after[to.ID], ids[reply.ID], answered[to.ID] = reply, -1, true
		if reply.Timestamp > c.UpdatedAt {
			c.UpdatedAt = reply.Timestamp
		}
		c.turned(reply.Timestamp)
	}
	if len(after) == 0 {
		return 0
	}
	// Each reply goes after the message it answers, and what followed the
	// message follows the reply.
	msgs := make([]Message, 0, len(c.Messages)+len(after))
	for _, m := range c.Messages {
		if m.ParentID != nil {
			if r, ok := after[*m.ParentID]; ok {
				m.ParentID = strp(r.ID)
			}
		}
		msgs = append(msgs, m)
		if r, ok := after[m.ID]; ok {
			msgs = append(msgs, r)
		}
	}
	c.Messages = msgs
	if c.ActiveBranchID != nil {
		if r, ok := after[*c.ActiveBranchID]; ok {
			c.ActiveBranchID = strp(r.ID)
		}
	}
	if t := c.pikoTip(); filled && t != tip {
		l := c.PWCode.clone()
		l.MarkFilled(t)
		c.PWCode = l
	}
	s.persist()
	return len(after)
}

// shown is the thread the chat shows (thread), by id.
func (c *Conversation) shown() map[string]bool {
	out := map[string]bool{}
	for _, m := range c.thread() {
		out[m.ID] = true
	}
	return out
}

// thread is the thread the chat shows, from its first message to its last.
func (c *Conversation) thread() []Message {
	at := map[string]int{}
	for i, m := range c.Messages {
		at[m.ID] = i
	}
	var out []Message
	seen := map[string]bool{}
	for cur := c.pikoTip(); cur != "" && !seen[cur]; {
		i, ok := at[cur]
		if !ok {
			break
		}
		seen[cur] = true
		out = append(out, c.Messages[i])
		if c.Messages[i].ParentID == nil {
			break
		}
		cur = *c.Messages[i].ParentID
	}
	slices.Reverse(out)
	return out
}

// dropRecovered takes out the reply kept from the session's history under
// the message parent, as the reply the Studio followed for it is kept
// (RecordReply): a message has one reply, and the one followed is whole.
// What followed the reply kept follows parent again.
func (c *Conversation) dropRecovered(parent string) {
	i := slices.IndexFunc(c.Messages, func(m Message) bool {
		return m.Role == "assistant" && IsRecoveredReply(m.ID) && m.ParentID != nil && *m.ParentID == parent
	})
	if i < 0 {
		return
	}
	id := c.Messages[i].ID
	for k := range c.Messages {
		if p := c.Messages[k].ParentID; p != nil && *p == id {
			c.Messages[k].ParentID = strp(parent)
		}
	}
	if c.ActiveBranchID != nil && *c.ActiveBranchID == id {
		c.ActiveBranchID = strp(parent)
	}
	c.Messages = slices.Delete(c.Messages, i, i+1)
}

// LacksPikoReply: the thread the chat shows has a message of the person's
// marked with piko's id, not Unsent, with no reply after it or after the
// messages steered into its turn, and the session has not been read for it
// as of the chat's last message (RepliesRead).
func (c *Conversation) LacksPikoReply() bool {
	if c == nil || c.PWCode == nil || c.PWCode.Session == "" {
		return false
	}
	tip := c.pikoTip()
	if tip == "" || c.PWCode.RepliesRead == c.PWCode.Session+" "+tip {
		return false
	}
	// A message of the person's with piko's id begins a turn; the messages
	// after it without one were steered into that turn, and its reply
	// follows the last of them.
	th := c.thread()
	for i, m := range th {
		if m.Role != "user" || m.PikoMessage == "" || m.Unsent {
			continue
		}
		j := i + 1
		for j < len(th) && th[j].Role == "user" && th[j].PikoMessage == "" && !th[j].Unsent {
			j++
		}
		if j == len(th) || th[j].Role != "assistant" {
			return true
		}
	}
	return false
}

// MarkRepliesRead marks the chat's session read for the replies the chat
// lacks, as of its last message: where piko has none for them, the chat is
// not read for them again until it has another last message.
func (s *Store) MarkRepliesRead(conversationID, session string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	c := s.find(conversationID)
	if c == nil || c.PWCode == nil || c.PWCode.Session != session {
		return
	}
	tip := c.pikoTip()
	if tip == "" || c.PWCode.RepliesRead == session+" "+tip {
		return
	}
	l := c.PWCode.clone()
	l.RepliesRead = session + " " + tip
	c.PWCode = l
	s.persist()
}
