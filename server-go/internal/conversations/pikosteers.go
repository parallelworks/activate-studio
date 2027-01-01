package conversations

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// A steer is what the person gives a running turn of piko's as direction
// (POST /direction). piko names it by a note id until it lands in the
// turn, and by a message id of its own after; only the frame that says it
// landed names both. So the chat cannot keep it among its messages when
// piko takes it (the session's history, read later, would add it a second
// time): the Studio keeps it in a list of its own, by chat, until a frame
// or a read of the session says what became of it (chat/pwcodesteers.go).
//
// The list is a file of its own beside the chats file, so nothing that
// reads, copies, exports or shares a chat takes it with the chat, and a
// version that does not know it leaves it alone.

// PikoSteer is one of a chat's steers not seen landing yet: by its session,
// or a message of the chat that waits in piko for its own turn (POST
// /messages answered queued), by Message, the chat's id for it, and Turn,
// the turn piko gave it; otherwise
// piko's note id for it and the piko turn it was given to ("" where the
// Studio did not know it; the note ids start again with each daemon), with
// the chat's message of that turn (After), when it was given (At, as the
// chat's timestamps are written), its words, how many pictures it named
// and the person who gave it.
type PikoSteer struct {
	Session  string `json:"session"`
	Note     string `json:"note"`
	Turn     string `json:"turn,omitempty"`
	After    string `json:"after,omitempty"`
	At       string `json:"at"`
	Text     string `json:"text"`
	Pictures int    `json:"pictures,omitempty"`
	Owner    string `json:"owner,omitempty"`
	Message  string `json:"message,omitempty"`
	// Attachments are the files of a message the page held, kept with it
	// as not sent (the page shows them as a message's attachments).
	Attachments json.RawMessage `json:"attachments,omitempty"`
	// Queued is a steer the Studio assistant's reply refused as too long
	// for its model: kept as not sent, its message is Queued.
	Queued bool `json:"queued,omitempty"`
}

// QueuedNote begins the note of a message the page held while a reply
// ran, by the page's id for it: one the chat's own queue took, or one the
// page says its reply failed for. Kept as not sent, it has one message,
// whichever way it came.
const QueuedNote = "queue-"

// NotRunningNote begins the note of a message piko's view sent while piko
// was not running, whose page went away before it went (chat,
// pwcodesendstart.go), by the view's name for it (its sendId). Its message
// is found by that name (NotRunningID), as the page asks for it when it
// loads again.
const NotRunningNote = "notrunning-"

// NotRunningID is the chat's id of the message kept as not sent under
// NotRunningNote with this name.
func NotRunningID(conversationID, sendID string) string {
	return sentID(conversationID, "steer\x00"+NotRunningNote+sendID, 0)
}

// Same is whether two entries are one steer: the same session, note id,
// turn, chat message it came after and time (and chat message, for one
// that waits). piko counts its note ids from note-1 again with each daemon,
// and a turn the Studio does not follow has no id here, so the note and the
// turn alone may name two steers.
func (p PikoSteer) Same(q PikoSteer) bool {
	return p.Session == q.Session && p.Note == q.Note && p.Turn == q.Turn && p.Message == q.Message && p.After == q.After && p.At == q.At
}

// maxPikoSteers is how many steers a chat keeps waiting; the oldest go
// first past it.
const maxPikoSteers = 64

func (s *Store) steersFile() string {
	return filepath.Join(filepath.Dir(s.file), "piko-steers.json")
}

// pikoSteers is the list, read once (under s.mu). A file that cannot be
// read is read again at each look, and its steers join those kept in
// memory meanwhile once it reads.
func (s *Store) loadPikoSteers() map[string][]PikoSteer {
	if s.pikoSteers == nil {
		s.pikoSteers = map[string][]PikoSteer{}
		s.steersKept.IndexBase, s.steersKept.File, s.steersKept.Kind = filepath.Dir(s.file), s.steersFile(), steersKind
		s.takeSteers(s.steersKept.Load())
		return s.pikoSteers
	}
	// One not read is looked at again; once it reads, the steers kept
	// meanwhile are written into it.
	if b, ok := s.steersKept.Again(); ok {
		s.takeSteers(b)
		if s.steersKept.Owed() {
			s.persistPikoSteers()
		}
	}
	return s.pikoSteers
}

// takeSteers puts the steers of a file read before those kept in memory,
// each once.
func (s *Store) takeSteers(b []byte) {
	var was map[string][]PikoSteer
	_ = json.Unmarshal(b, &was)
	for id, l := range was {
		mem := s.pikoSteers[id]
		var out []PikoSteer
		for _, p := range l {
			if !slices.ContainsFunc(mem, p.Same) && !slices.ContainsFunc(out, p.Same) {
				out = append(out, p)
			}
		}
		out = append(out, mem...)
		if len(out) > maxPikoSteers {
			out = out[len(out)-maxPikoSteers:]
		}
		s.pikoSteers[id] = out
	}
}

// steersKind is what piko-steers.json holds.
func steersKind(b []byte) bool {
	var v map[string][]PikoSteer
	return json.Unmarshal(b, &v) == nil
}

// persistPikoSteers writes the list, or keeps it in memory only while the
// file cannot be read.
func (s *Store) persistPikoSteers() {
	was, err := s.steersKept.Before()
	if err != nil {
		return
	}
	s.takeSteers(was)
	all := s.pikoSteers
	for id, l := range all {
		if len(l) == 0 {
			delete(all, id)
		}
	}
	file := s.steersFile()
	if len(all) == 0 {
		os.Remove(file)
		return
	}
	b, err := json.MarshalIndent(all, "", " ")
	if err != nil {
		return
	}
	tmp := fmt.Sprintf("%s.%d.tmp", file, os.Getpid())
	os.Remove(tmp)
	if os.WriteFile(tmp, b, private) == nil {
		_ = os.Rename(tmp, file)
	}
}

// AddPikoSteer keeps a steer piko took for a chat, once.
func (s *Store) AddPikoSteer(conversationID string, p PikoSteer) {
	if conversationID == "" || p.Session == "" || (p.Note == "" && p.Message == "") {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	all := s.loadPikoSteers()
	l := all[conversationID]
	if slices.ContainsFunc(l, p.Same) {
		return
	}
	l = append(slices.Clone(l), p)
	if len(l) > maxPikoSteers {
		l = l[len(l)-maxPikoSteers:]
	}
	all[conversationID] = l
	s.persistPikoSteers()
}

// PikoSteers is a chat's steers not seen landing yet, in the order given.
func (s *Store) PikoSteers(conversationID string) []PikoSteer {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.loadPikoSteers()[conversationID])
}

// HasPikoSteers is whether a chat has any.
func (s *Store) HasPikoSteers(conversationID string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.loadPikoSteers()[conversationID]) > 0
}

// DropPikoSteers takes out a chat's steers that drop says, and answers
// them.
func (s *Store) DropPikoSteers(conversationID string, drop func(PikoSteer) bool) []PikoSteer {
	s.mu.Lock()
	defer s.mu.Unlock()
	all := s.loadPikoSteers()
	var out, rest []PikoSteer
	for _, p := range all[conversationID] {
		if drop(p) {
			out = append(out, p)
		} else {
			rest = append(rest, p)
		}
	}
	if len(out) > 0 {
		all[conversationID] = rest
		s.persistPikoSteers()
	}
	return out
}

// dropPikoSteersOf forgets the steers of chats that are gone (under s.mu).
func (s *Store) dropPikoSteersOf(ids []string) {
	all := s.loadPikoSteers()
	changed := false
	for _, id := range ids {
		if _, ok := all[id]; ok {
			delete(all, id)
			changed = true
		}
	}
	if changed {
		s.persistPikoSteers()
	}
}

// SteerUnsent puts a steer piko lost into the chat as a message of the
// person's that was not sent, after the turn it was given to (its chat
// message, the replies to it, and the steers of that turn put in before
// it), or at the chat's end where that turn is not found or the chat
// branches there. It answers the message's id; the same steer twice is put
// in once.
func (s *Store) SteerUnsent(conversationID string, p PikoSteer) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	c := s.find(conversationID)
	if c == nil {
		return ""
	}
	id := sentID(conversationID, strings.Join([]string{"steer", p.Session, p.Note, p.Turn, p.At}, "\x00"), 0)
	if strings.HasPrefix(p.Note, QueuedNote) || strings.HasPrefix(p.Note, NotRunningNote) {
		id = sentID(conversationID, "steer\x00"+p.Note, 0)
	}
	if slices.ContainsFunc(c.Messages, func(m Message) bool { return m.ID == id }) {
		return id
	}
	msg := Message{ID: id, Role: "user", Content: strp(p.Text), Timestamp: p.At, Unsent: true, UnsentIn: id, PicturesLeft: p.Pictures, Attachments: p.Attachments,
		Queued: p.Queued}
	if msg.Timestamp == "" {
		msg.Timestamp = iso(s.now())
	}
	at := slices.IndexFunc(c.Messages, func(m Message) bool { return m.ID == p.After && p.After != "" })
	if at >= 0 {
		// The turn's message, what answers it, and the messages kept as not
		// sent, without piko's id, from before this one (the turn's steers
		// put in before it).
		for at+1 < len(c.Messages) {
			n := c.Messages[at+1]
			if n.ParentID == nil || *n.ParentID != c.Messages[at].ID {
				break
			}
			if n.Role == "user" && !strings.HasPrefix(n.ID, "note-") && !(n.Unsent && n.PikoMessage == "" && n.Timestamp <= msg.Timestamp) {
				break
			}
			at++
		}
	}
	if at < 0 || (at+1 < len(c.Messages) && (c.Messages[at+1].ParentID == nil || *c.Messages[at+1].ParentID != c.Messages[at].ID)) {
		// At the chat's end.
		msg.ParentID = afterNotes(c, openAt(c))
		c.Messages = append(c.Messages, msg)
		c.ActiveBranchID = strp(id)
	} else {
		prev := c.Messages[at].ID
		msg.ParentID = strp(prev)
		if at+1 < len(c.Messages) {
			c.Messages[at+1].ParentID = strp(id)
		} else if c.ActiveBranchID == nil || *c.ActiveBranchID == prev {
			c.ActiveBranchID = strp(id)
		}
		c.Messages = slices.Insert(c.Messages, at+1, msg)
	}
	c.UpdatedAt = iso(s.now())
	c.turned(msg.Timestamp)
	s.persist()
	return id
}

// KeepFailed keeps a message of the person's whose reply failed before
// the chat had it (piko was refused before the turn was kept), by the
// page's id, words and files, as not sent at the chat's end; true where
// the chat has it now. A message the chat has already is left as it is.
func (s *Store) KeepFailed(conversationID, id, text string, attachments json.RawMessage) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	c := s.find(conversationID)
	if c == nil || id == "" || strings.TrimSpace(text) == "" && len(attachments) == 0 {
		return false
	}
	if slices.ContainsFunc(c.Messages, func(m Message) bool { return m.ID == id }) {
		return true
	}
	now := iso(s.now())
	c.Messages = append(c.Messages, Message{ID: id, Role: "user", Content: strp(text), ParentID: afterNotes(c, openAt(c)), Timestamp: now, Unsent: true, UnsentIn: id, Attachments: attachments})
	c.ActiveBranchID = strp(id)
	c.UpdatedAt = now
	c.turned(now)
	s.persist()
	return true
}

// openAt is the message a chat is open at, which the next one follows.
func openAt(c *Conversation) *string {
	if c.ActiveBranchID != nil && *c.ActiveBranchID != "" {
		return c.ActiveBranchID
	}
	if n := len(c.Messages); n > 0 {
		return &c.Messages[n-1].ID
	}
	return nil
}
