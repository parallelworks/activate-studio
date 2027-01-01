// Package conversations is server/src/conversations.ts: the server-side
// conversation store, one JSON file beside the index
// (INDEX_BASE/conversations.json, JSON.stringify(all, null, 1), written
// through a rename), the markdown transcript of a conversation that a
// person saves to a library (chat-sessions/), the steering queue of a
// running reply, and the conversation routes.
//
// The file is reread when its size, modification time or inode changes,
// so a note another process appends (Node's run watcher, while it runs)
// is seen, and the Node store rereads it the same way.
package conversations

import (
	"bytes"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/jsonobj"
	"github.com/parallelworks/activate-studio/server-go/internal/unread"
)

const maxConversations = 500

// ExportDir is the folder of a library that saved transcripts go to.
// Nothing is written there unless someone saves a chat.
const ExportDir = "chat-sessions"

// NoReplyNote is NO_REPLY_NOTE.
// NotSentNote is what a message of the person's that was not sent says,
// once messages came after it, or where it waited in the chat's queue.
const NotSentNote = "This message was not sent. Retry sends it again at the end of the chat."

const NoReplyNote = "No reply was saved for this message. It was stopped or interrupted, for example by a restart of the Studio, before the assistant answered."

// Hooks are what the store asks of other modules.
type Hooks struct {
	// Log reports a problem the store cannot return.
	Log func(msg string)
}

// Store is the module's state.
type Store struct {
	file string
	// kept is endpoints.go's file beside it: what an older version drops.
	kept   string
	kbRoot string
	hooks  Hooks
	now    func() time.Time

	mu    sync.Mutex
	all   []*Conversation
	stamp string
	// unread is the chats files not read (unread.go): the chats file
	// until it is moved aside, and those moved aside.
	unread      []*unreadFile
	lookedAside bool
	// shown: the files not read are on the Notices page (tell).
	shown bool
	// anew is the chats of an id from a page made while a chats file was
	// not read: the same chat begun anew, put together with it once read.
	anew map[string]bool

	writeMu sync.Mutex
	// keptWritten is the kept file's content as last written or read.
	keptWritten []byte
	// keptErr is why the kept file was not read at its last look
	// (readKept): it is not written over until it is.
	keptErr error
	// writes counts the chats file's writes (under writeMu), for tests.
	writes int

	answering map[string]int
	steers    map[string][]Steer
	// refused is the steers a chat's reply refused as too long for its
	// model: the page sends them after the reply, else they are kept.
	refused map[string][]Steer
	// pikoSteers is the chats' steers piko took and the Studio has not
	// seen landing (pikosteers.go), nil until read.
	pikoSteers map[string][]PikoSteer
	// steersKept: the steers file's last read. One that cannot be read is
	// read again at the next look, and not written over (unread.Kept).
	steersKept unread.Kept
}

// Steer is a message sent while a reply runs.
type Steer struct {
	ID   string `json:"id"`
	Text string `json:"text"`
	// At is when it came.
	At time.Time `json:"-"`
}

// New is the store of indexBase's conversations.json.
func New(indexBase, kbRoot string, hooks Hooks) *Store {
	s := &Store{file: filepath.Join(indexBase, "conversations.json"), kept: filepath.Join(indexBase, keptName), kbRoot: kbRoot, hooks: hooks, now: time.Now,
		answering: map[string]int{}, steers: map[string][]Steer{}, refused: map[string][]Steer{}}
	s.close()
	return s
}

// private is the mode of the file: chats are read through the Studio, not
// by the other accounts of its host.
const private = 0o600

// close takes a file an earlier version left open to other accounts, and a
// write of its own that was cut short, back to the Studio's account.
func (s *Store) close() {
	left, _ := filepath.Glob(s.file + ".*.tmp")
	keptLeft, _ := filepath.Glob(s.kept + ".*.tmp")
	for _, f := range append(append(left, keptLeft...), s.file, s.kept) {
		st, err := os.Lstat(f)
		if err != nil || !st.Mode().IsRegular() || st.Mode().Perm()&^private == 0 {
			continue
		}
		if err := os.Chmod(f, private); err != nil && s.hooks.Log != nil {
			s.hooks.Log("other accounts on this host may be able to read the chats: " + err.Error())
		}
	}
}

// Now is the store's clock as an ISO string.
func (s *Store) Now() string { return iso(s.now()) }

func iso(t time.Time) string { return t.UTC().Format("2006-01-02T15:04:05.000Z") }

func stampOf(file string) string {
	st, err := os.Stat(file)
	if err != nil {
		return ""
	}
	return fmt.Sprintf("%d:%d:%s", st.Size(), st.ModTime().UnixNano(), inode(st))
}

// load is load(): the cache, reread when the file changed, or while a
// chats file is not read (unread.go). Call with mu.
func (s *Store) load() []*Conversation {
	s.lookAside()
	st := stampOf(s.file)
	if s.all != nil && st == s.stamp && len(s.unread) == 0 {
		return s.all
	}
	if u := s.unreadAt(s.file); s.all == nil || st != s.stamp || u != nil && (u.stamp == "" || u.stamp != st) {
		s.read(st)
	}
	s.readAside()
	s.tell()
	return s.all
}

// read reads the chats file, whose stamp is st. Call with mu.
func (s *Store) read(st string) {
	b, err := os.ReadFile(s.file)
	var all []*Conversation
	var jerr error
	if err == nil {
		jerr = json.Unmarshal(b, &all)
	}
	if err == nil && jerr == nil {
		// What an older version dropped from the links is put back before
		// anything writes the file again from them.
		s.restoreKept(all)
		u := s.unreadAt(s.file)
		if u == nil {
			s.all = all
		} else {
			// Read at last: its chats are put with those in memory
			// (takeBack), and written with them. Where memory does not
			// hold all of it, it is still not written over: it is moved
			// aside first, and not read again until it changes.
			mem := len(s.all)
			chats, msgs := s.takeBack(all)
			c, m := s.missing(all)
			if c+m > 0 {
				u.why, u.stamp = "not all of it is in memory", st
				s.log(fmt.Sprintf("the chats file %s reads now: %d chats and %d messages of it are back, but %d chats and %d messages of it are not in memory, so it is moved aside before the next write", s.file, chats, msgs, c, m))
			} else {
				s.dropUnread(u)
				s.log(fmt.Sprintf("the chats file %s reads now: %d chats and %d messages of it are back", s.file, chats, msgs))
			}
			if mem > 0 {
				s.stamp = st
				s.persist()
				return
			}
		}
		s.stamp = st
		// Kept from the first read on, not only from a chat's write: a
		// roll back before any write would leave nothing to restore from.
		if slices.ContainsFunc(s.all, func(c *Conversation) bool { return keepable(c.PWCode) }) {
			s.writeMu.Lock()
			s.writeKept()
			s.writeMu.Unlock()
		}
		return
	}
	if errors.Is(err, fs.ErrNotExist) {
		// None, or gone after a read: what is in memory is kept.
		if u := s.unreadAt(s.file); u != nil {
			s.dropUnread(u)
		}
	} else {
		stamp := ""
		if err == nil {
			stamp = st
		}
		s.unreadHere(whyUnread(err, jerr), stamp)
	}
	if s.all == nil {
		s.all = []*Conversation{}
	}
	s.stamp = st
}

// persist writes the snapshot through a rename. Call with mu.
func (s *Store) persist() {
	b, err := jsonobj.Marshal(s.all)
	if err != nil {
		return
	}
	if len(s.all) == 0 {
		b = []byte("[]")
	} else if b, err = jsonobj.IndentJS(b, " "); err != nil {
		return
	}
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	// A file the Studio did not read is moved aside first, or not written.
	if u := s.unreadAt(s.file); u != nil && !s.setAside(u) {
		return
	}
	tmp := fmt.Sprintf("%s.%d.tmp", s.file, os.Getpid())
	// Removed first: one left by a write cut short keeps its mode.
	os.Remove(tmp)
	if os.WriteFile(tmp, b, private) != nil {
		return
	}
	// The stamp is the written file's, taken before the rename: one taken
	// after could be a write of Node's that landed in between, which would
	// then never be read.
	st := stampOf(tmp)
	if os.Rename(tmp, s.file) == nil {
		s.stamp = st
		s.writes++
		s.writeKept()
	}
}

func (s *Store) find(id string) *Conversation {
	for _, c := range s.load() {
		if c.ID == id {
			return c
		}
	}
	return nil
}

// Get is getConversation(id): a copy, or nil.
func (s *Store) Get(id string) *Conversation {
	s.mu.Lock()
	defer s.mu.Unlock()
	c := s.find(id)
	if c == nil {
		return nil
	}
	return c.Clone()
}

// List is every conversation, as stored (copies).
func (s *Store) List() []*Conversation {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]*Conversation, 0, len(s.load()))
	for _, c := range s.load() {
		out = append(out, c.Clone())
	}
	return out
}

// UUID is crypto.randomUUID().
func UUID() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

func strp(s string) *string { return &s }

// ownedChat is the conversation, made when there is none, with owner as
// its owner where it has none.
func (s *Store) ownedChat(conversationID, owner, now string) *Conversation {
	c := s.find(conversationID)
	if c == nil {
		var o *string
		if owner != "" {
			o = strp(owner)
		}
		// Made: listed by that until its first turn (LastTurn).
		c = &Conversation{ID: conversationID, Owner: o, CreatedAt: now, UpdatedAt: now, LastTurnAt: now, Messages: []Message{}}
		s.all = append(s.load(), c)
		s.begunAnew(conversationID)
	}
	if owner != "" && c.OwnerName() == "" {
		c.Owner = strp(owner)
	}
	return c
}

// RecordUserTurn is recordUserTurn.
func (s *Store) RecordUserTurn(conversationID, userMessageID, content string, parentID *string, owner string) {
	s.RecordUserTurnWith(conversationID, userMessageID, content, parentID, owner, nil)
}

// RecordUserTurnWith is RecordUserTurn for a message with attachments, in
// the form the page shows them.
func (s *Store) RecordUserTurnWith(conversationID, userMessageID, content string, parentID *string, owner string, attachments json.RawMessage) {
	if conversationID == "" {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	now := iso(s.now())
	c := s.ownedChat(conversationID, owner, now)
	if userMessageID != "" {
		for i := range c.Messages {
			if m := &c.Messages[i]; m.ID == userMessageID {
				// Sent again (a Retry in its place): it may get there now.
				changed := false
				if m.Unsent {
					m.Unsent, m.UnsentIn, m.SentAgainAs, m.Dismissed, m.Refused, m.RefusedInstall, m.Queued, changed = false, "", "", false, "", false, false, true
				}
				// Edited before anything answered it: its words are the
				// ones sent now, in its place.
				if !answered(c, m.ID) && (m.Text() != content || !bytes.Equal(m.Attachments, attachments)) {
					m.Content, m.Attachments, m.Timestamp, changed = strp(content), attachments, now, true
				}
				if changed {
					c.UpdatedAt = now
					c.turned(now)
					s.persist()
				}
				return
			}
		}
	}
	id := userMessageID
	if id == "" {
		id = UUID()
	}
	parentID = dropQueued(c, content, attachments)(parentID)
	// A Retry at the end of the chat of a message that was not sent: that
	// message stays where it was, as history, and names its copy.
	for i := range c.Messages {
		if m := &c.Messages[i]; m.Role == "user" && m.Unsent && m.SentAgainAs == "" && m.Text() == content && sameAttachments(m.Attachments, attachments) {
			m.SentAgainAs = id
		}
	}
	parentID = afterNotes(c, parentID)
	c.Messages = append(c.Messages, Message{ID: id, Role: "user", Content: strp(content), ParentID: parentID, Timestamp: now, Attachments: attachments})
	if userMessageID != "" {
		c.ActiveBranchID = strp(userMessageID)
	}
	c.UpdatedAt = now
	c.turned(now)
	s.persist()
}

// RetriedAs keeps that the message of the person's id was sent again as
// the message as, at the end of the chat, by its Retry: it is marked as
// not sent with its copy named (SentAgainAs), as a message not sent whose
// Retry sent it at the end is, so the chat, its copies and the model have
// the copy alone. Only a message with the copy's words and attachments
// that no reply answers is marked: a failed reply's steps (parts, with no
// words) answer it, and it stays with them, a tool may have changed a
// file. Where the message names a copy the chat holds, the Retry was of
// that copy (a copy's own Retry names the first message): the names are
// followed to the last.
func (s *Store) RetriedAs(conversationID, id, as string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	c := s.find(conversationID)
	if c == nil {
		return
	}
	at := func(id string) int {
		return slices.IndexFunc(c.Messages, func(m Message) bool { return m.ID == id && m.Role == "user" })
	}
	i, j := at(id), at(as)
	for n := 0; i >= 0 && n < len(c.Messages); n++ {
		next := c.Messages[i].SentAgainAs
		k := at(next)
		if next == "" || k < 0 || k == j {
			break
		}
		i, id = k, next
	}
	if i < 0 || j < 0 || i == j {
		return
	}
	m, copied := &c.Messages[i], c.Messages[j]
	replied := slices.ContainsFunc(c.Messages, func(x Message) bool {
		return x.Role == "assistant" && x.ParentID != nil && *x.ParentID == id && (x.Text() != "" || len(x.Parts) > 0)
	})
	if replied || m.SentAgainAs == as || m.Text() != copied.Text() || !sameAttachments(m.Attachments, copied.Attachments) {
		return
	}
	m.Unsent, m.SentAgainAs, m.Queued = true, as, false
	s.persist()
}

// dropQueued takes out of c the first message kept as not sent from the
// chat's queue (Queued) with these words and files: the page sent it after
// all (it was on another chat as the reply ended), or its Retry did, so it
// stands once, where it was sent. What hung under it hangs under its
// parent. It answers the parent to use for one that named it.
func dropQueued(c *Conversation, content string, attachments json.RawMessage) func(*string) *string {
	i := slices.IndexFunc(c.Messages, func(m Message) bool {
		return m.Role == "user" && m.Unsent && m.Queued && m.SentAgainAs == "" &&
			strings.TrimSpace(m.Text()) == strings.TrimSpace(content) && sameAttachments(m.Attachments, attachments)
	})
	if i < 0 {
		return func(p *string) *string { return p }
	}
	gone, up := c.Messages[i].ID, c.Messages[i].ParentID
	lift := func(p *string) *string {
		if p != nil && *p == gone {
			return up
		}
		return p
	}
	c.Messages = slices.Delete(c.Messages, i, i+1)
	for j := range c.Messages {
		c.Messages[j].ParentID = lift(c.Messages[j].ParentID)
	}
	c.ActiveBranchID = lift(c.ActiveBranchID)
	return lift
}

// answered reports whether a message hangs under the message id.
func answered(c *Conversation, id string) bool {
	return slices.ContainsFunc(c.Messages, func(m Message) bool { return m.ParentID != nil && *m.ParentID == id })
}

// sameAttachments compares two messages' attachments by their files' ids.
func sameAttachments(a, b json.RawMessage) bool {
	ids := func(r json.RawMessage) []string {
		var l []struct {
			ID string `json:"id"`
		}
		_ = json.Unmarshal(r, &l)
		out := make([]string, len(l))
		for i, x := range l {
			out[i] = x.ID
		}
		return out
	}
	return slices.Equal(ids(a), ids(b))
}

// MarkUnsent keeps that a message of the person's did not reach the pw
// code it was for. It stays in the chat, to be sent again.
func (s *Store) MarkUnsent(conversationID, messageID string) {
	s.MarkUnsentIn(conversationID, messageID, messageID)
}

// MarkUnsentOnce is MarkUnsent for a copy of a message that may have a
// card already: an earlier message not sent with the same words and
// attachments is named sent again as this one, so the chat offers one.
func (s *Store) MarkUnsentOnce(conversationID, messageID string) {
	s.MarkUnsent(conversationID, messageID)
	s.mu.Lock()
	defer s.mu.Unlock()
	c := s.find(conversationID)
	if c == nil {
		return
	}
	i := slices.IndexFunc(c.Messages, func(m Message) bool { return m.ID == messageID && m.Role == "user" && m.Unsent })
	if i < 0 {
		return
	}
	own := c.Messages[i]
	changed := false
	for j := range c.Messages[:i] {
		if m := &c.Messages[j]; m.Role == "user" && m.Unsent && m.SentAgainAs == "" && !m.Dismissed && m.Text() == own.Text() && sameAttachments(m.Attachments, own.Attachments) {
			m.SentAgainAs, changed = messageID, true
		}
	}
	if changed {
		s.persist()
	}
}

// DismissUnsent puts away a message of the person's that was not sent:
// it stays in the chat, not sent, and is offered no more. ok is false
// where there is no such message; sent, where it was sent.
func (s *Store) DismissUnsent(conversationID, messageID string) (ok, sent bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	c := s.find(conversationID)
	if c == nil {
		return false, false
	}
	i := slices.IndexFunc(c.Messages, func(m Message) bool { return m.ID == messageID && m.Role == "user" })
	if i < 0 {
		return false, false
	}
	m := &c.Messages[i]
	if !m.Unsent {
		return true, true
	}
	if !m.Dismissed {
		m.Dismissed = true
		s.persist()
	}
	return true, false
}

// MarkUnsentIn is MarkUnsent for a message that went with the turn whose
// own message is turn.
func (s *Store) MarkUnsentIn(conversationID, messageID, turn string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	c := s.find(conversationID)
	if c == nil || messageID == "" {
		return
	}
	if i := slices.IndexFunc(c.Messages, func(m Message) bool { return m.ID == messageID && m.Role == "user" }); i >= 0 && (!c.Messages[i].Unsent || c.Messages[i].UnsentIn != turn) {
		c.Messages[i].Unsent, c.Messages[i].UnsentIn = true, turn
		s.persist()
	}
}

// MarkRefused keeps why the Studio refused the turn a message not sent
// began (what the page was told), and whether the way on is Install piko,
// for the message to say again on read (WithUnanswered).
func (s *Store) MarkRefused(conversationID, messageID, why string, install bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	c := s.find(conversationID)
	if c == nil || messageID == "" {
		return
	}
	install = install && why != ""
	if i := slices.IndexFunc(c.Messages, func(m Message) bool { return m.ID == messageID && m.Role == "user" && m.Unsent }); i >= 0 && (c.Messages[i].Refused != why || c.Messages[i].RefusedInstall != install) {
		c.Messages[i].Refused, c.Messages[i].RefusedInstall = why, install
		s.persist()
	}
}

// DropUserTurn takes back a turn of the person's whose message reached
// nothing: the page keeps what they typed. One something follows stays.
func (s *Store) DropUserTurn(conversationID, messageID string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	c := s.find(conversationID)
	if c == nil || messageID == "" {
		return
	}
	at := slices.IndexFunc(c.Messages, func(m Message) bool { return m.ID == messageID && m.Role == "user" })
	if at < 0 || slices.ContainsFunc(c.Messages, func(m Message) bool { return m.ParentID != nil && *m.ParentID == messageID }) {
		return
	}
	if c.ActiveBranchID != nil && *c.ActiveBranchID == messageID {
		c.ActiveBranchID = c.Messages[at].ParentID
	}
	c.Messages = slices.Delete(c.Messages, at, at+1)
	s.persist()
}

// afterNotes is the message a new user turn follows: its parent, or the
// last of the notes added under that parent since (a transfer or a run that
// finished), which a page that has not reloaded does not know of. Without
// it the turn would start a branch beside the notes and hide them. Notes
// that already have a reply below them are left as they are.
func afterNotes(c *Conversation, parent *string) *string {
	if parent == nil {
		return nil
	}
	cur := *parent
	for {
		next := ""
		for _, m := range c.Messages {
			if m.ParentID == nil || *m.ParentID != cur {
				continue
			}
			if !strings.HasPrefix(m.ID, "note-") {
				if cur != *parent {
					return parent
				}
				continue
			}
			next = m.ID
		}
		if next == "" {
			break
		}
		cur = next
	}
	if cur == *parent {
		return parent
	}
	return strp(cur)
}

// AppendNote is appendConversationNote.
func (s *Store) AppendNote(conversationID, content string) bool {
	return s.AppendNoteKind(conversationID, "", content)
}

// AppendNoteKind appends a note whose id names its kind ("note-engine-...",
// say), so the chat can tell it from other notes.
func (s *Store) AppendNoteKind(conversationID, kind, content string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	c := s.find(conversationID)
	if c == nil {
		return false
	}
	var parent *string
	if n := len(c.Messages); n > 0 {
		parent = strp(c.Messages[n-1].ID)
	}
	now := s.now()
	prefix := "note-"
	if kind != "" {
		prefix += kind + "-"
	}
	c.Messages = append(c.Messages, Message{ID: fmt.Sprintf("%s%s-%s", prefix, base36(now.UnixMilli()), randBase36(5)), Role: "assistant", Content: strp(content), ParentID: parent, Timestamp: iso(now)})
	c.UpdatedAt = iso(s.now())
	s.persist()
	return true
}

// RecordAssistantTurn is recordAssistantTurn.
func (s *Store) RecordAssistantTurn(conversationID string, m Message) {
	if conversationID == "" {
		return
	}
	s.mu.Lock()
	c := s.find(conversationID)
	if c == nil {
		s.mu.Unlock()
		return
	}
	c.Messages = append(c.Messages, m)
	c.ActiveBranchID = strp(m.ID)
	c.UpdatedAt = m.Timestamp
	c.turned(m.Timestamp)
	s.persist()
	s.mu.Unlock()
}

// RecordReply keeps a pw code session's reply. What the person sent while
// it was written follows it, as the session takes it up then, and the chat
// stays open at the last of that; one that waited so is put just before its
// own reply, so the messages are in the order the session had them.
func (s *Store) RecordReply(conversationID string, m Message) {
	s.mu.Lock()
	defer s.mu.Unlock()
	c := s.find(conversationID)
	if c == nil {
		return
	}
	waiting := false
	if m.ParentID != nil {
		c.dropRecovered(*m.ParentID)
		at := func(id string) int { return slices.IndexFunc(c.Messages, func(x Message) bool { return x.ID == id }) }
		if i := at(*m.ParentID); i >= 0 {
			if asked := c.Messages[i]; asked.ParentID != nil && at(*asked.ParentID) > i {
				c.Messages = append(slices.Delete(c.Messages, i, i+1), asked)
			}
		}
		for i := range c.Messages {
			if x := &c.Messages[i]; x.Role == "user" && x.ParentID != nil && *x.ParentID == *m.ParentID {
				x.ParentID, waiting = strp(m.ID), true
			}
		}
	}
	c.Messages = append(c.Messages, m)
	if !waiting {
		c.ActiveBranchID = strp(m.ID)
	}
	c.UpdatedAt = m.Timestamp
	c.turned(m.Timestamp)
	s.persist()
}

// WithdrawUserTurn takes back a message that waited for its turn in a pw
// code session; what was sent after it follows what it followed.
func (s *Store) WithdrawUserTurn(conversationID, messageID string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	c := s.find(conversationID)
	if c == nil {
		return
	}
	at := slices.IndexFunc(c.Messages, func(m Message) bool { return m.ID == messageID && m.Role == "user" })
	if at < 0 {
		return
	}
	parent := c.Messages[at].ParentID
	for i := range c.Messages {
		if x := &c.Messages[i]; x.ParentID != nil && *x.ParentID == messageID {
			x.ParentID = parent
		}
	}
	if c.ActiveBranchID != nil && *c.ActiveBranchID == messageID {
		c.ActiveBranchID = parent
	}
	c.Messages = slices.Delete(c.Messages, at, at+1)
	s.persist()
}

// SettleHeld is settleHeldPart.
func (s *Store) SettleHeld(conversationID, messageID, toolCallID, name, status, result string, d *Decision, answer string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	c := s.find(conversationID)
	if c == nil {
		return false
	}
	for i := range c.Messages {
		m := &c.Messages[i]
		if m.ID != messageID {
			continue
		}
		if m.Parts == nil {
			return false
		}
		for j := range m.Parts {
			p := &m.Parts[j]
			if p.ID != toolCallID {
				continue
			}
			if p.Kind == "tool_call" {
				p.Name, p.Status, p.Result, p.Decision = name, status, strp(result), d
			} else {
				p.Resolved, p.Answer = true, answer
			}
		}
		s.persist()
		return true
	}
	return false
}

// ToolsUsedIn is toolsUsedIn(id, 8).
func (s *Store) ToolsUsedIn(conversationID string) []string {
	if conversationID == "" {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	c := s.find(conversationID)
	if c == nil {
		return nil
	}
	msgs := c.Messages
	if len(msgs) > 8 {
		msgs = msgs[len(msgs)-8:]
	}
	var out []string
	seen := map[string]bool{}
	for _, m := range msgs {
		for _, p := range m.Parts {
			if p.Kind == "tool_call" && !seen[p.Name] {
				seen[p.Name] = true
				out = append(out, p.Name)
			}
		}
	}
	return out
}

/* ---- answering and steering ---- */

// BeginAnswer is beginAnswer(id): the conversation is being answered until
// the returned function runs.
func (s *Store) BeginAnswer(conversationID string) func() {
	if conversationID == "" {
		return func() {}
	}
	s.mu.Lock()
	s.answering[conversationID]++
	s.mu.Unlock()
	var once sync.Once
	return func() {
		once.Do(func() {
			s.mu.Lock()
			defer s.mu.Unlock()
			n := s.answering[conversationID] - 1
			if n > 0 {
				s.answering[conversationID] = n
			} else {
				delete(s.answering, conversationID)
				delete(s.steers, conversationID)
				delete(s.refused, conversationID)
			}
		})
	}
}

// WithdrawSteer takes back a steer the reply has not taken in, or one it
// refused.
func (s *Store) WithdrawSteer(conversationID, id string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, queue := range []map[string][]Steer{s.steers, s.refused} {
		list := queue[conversationID]
		if i := slices.IndexFunc(list, func(x Steer) bool { return x.ID == id }); i >= 0 {
			queue[conversationID] = slices.Delete(slices.Clone(list), i, i+1)
			return true
		}
	}
	return false
}

// RefuseSteer keeps a steer the reply refused, until the reply's end.
func (s *Store) RefuseSteer(conversationID string, steer Steer) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.refused[conversationID] = append(s.refused[conversationID], steer)
}

// TakeRefusedSteers is, as a reply that refused a steer ends, those it
// refused that were not taken back, then those still in the chat's queue
// (the reply takes none after one it refused): taken, for the caller to
// keep. Nil where it refused none.
func (s *Store) TakeRefusedSteers(conversationID string) []Steer {
	s.mu.Lock()
	defer s.mu.Unlock()
	list := s.refused[conversationID]
	delete(s.refused, conversationID)
	if len(list) == 0 {
		return nil
	}
	if s.answering[conversationID] <= 1 {
		list = append(list, s.steers[conversationID]...)
		delete(s.steers, conversationID)
	}
	return list
}

// WithdrawSteerText takes a steer with these words out of the chat's
// queue (the first, where several have them): the session's view passed
// it on to piko itself.
func (s *Store) WithdrawSteerText(conversationID, text string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	list := s.steers[conversationID]
	i := slices.IndexFunc(list, func(x Steer) bool { return strings.TrimSpace(x.Text) == strings.TrimSpace(text) })
	if i < 0 {
		return false
	}
	s.steers[conversationID] = slices.Delete(slices.Clone(list), i, i+1)
	return true
}

// QueueSteer is queueSteer.
func (s *Store) QueueSteer(conversationID, id, text string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.answering[conversationID] == 0 {
		return false
	}
	list := s.steers[conversationID]
	for _, x := range list {
		if x.ID == id {
			return true
		}
	}
	s.steers[conversationID] = append(list, Steer{ID: id, Text: text, At: s.now()})
	return true
}

// TakeSteers is takeSteers.
func (s *Store) TakeSteers(conversationID string) []Steer {
	if conversationID == "" {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	list := s.steers[conversationID]
	delete(s.steers, conversationID)
	return list
}

// TakeLeftSteers is the chat's queue of steers as its last answer ends
// (the caller's own, still counted): taken, for the caller to keep. While
// another answer runs, the queue is that one's, and nothing is taken.
func (s *Store) TakeLeftSteers(conversationID string) []Steer {
	if conversationID == "" {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.answering[conversationID] > 1 {
		return nil
	}
	list := s.steers[conversationID]
	delete(s.steers, conversationID)
	return list
}

// Answering says a reply is being written in the conversation.
func (s *Store) Answering(id string) bool { return s.isAnswering(id) }

func (s *Store) isAnswering(id string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.answering[id] > 0
}

/* ---- read-time decorations ---- */

// WithUnanswered is withUnanswered(c): a message of the person's that
// nothing answered says so (NoReplyNote). In a chat the Studio answers, one
// that was not sent says so too, with the Retry that sends it at the end
// of the chat (NotSentNote), once messages came after it or where it
// waited in the chat's queue (Queued); one sent again
// so is marked NotSent, with no error: its copy at the end is the one that
// counts. One the Studio refused before it kept its turn, or whose reply
// failed before any of it was said, with nothing after it, says why
// (Refused) in place of NoReplyNote, flagged Install where the way on is
// Install piko.
func (s *Store) WithUnanswered(c *Conversation) *Conversation {
	if s.isAnswering(c.ID) {
		return withoutSentAgain(c, c)
	}
	return withoutSentAgain(c, s.withUnanswered(c))
}

// withoutSentAgain is d, read from c, less the messages of the person's not
// sent whose copy c holds (sentAgain) and what answers them: the chat shows
// the copy, where its Retry sent it, and every other message where it was.
// The record keeps them. A piko chat's session view needs none of them: its
// Not sent cards leave them out too.
func withoutSentAgain(c, d *Conversation) *Conversation {
	out := againOut(c)
	if len(out) == 0 {
		return d
	}
	if d == c {
		d = c.Clone()
	}
	d.Messages = slices.DeleteFunc(d.Messages, func(m Message) bool { return out[m.ID] })
	return d
}

func (s *Store) withUnanswered(c *Conversation) *Conversation {
	parents := map[string]bool{}
	for _, m := range c.Messages {
		if m.ParentID != nil && *m.ParentID != "" {
			parents[*m.ParentID] = true
		}
	}
	// A piko chat's session view gives its messages not sent their cards;
	// one moved to the Studio's assistant is drawn as the Studio's are.
	studios := c.PWCode == nil || c.Engine == "studio"
	// A message kept as not sent after another of the person's not sent
	// waited behind it, for a reply that failed: it was not sent, and was
	// not stopped either.
	unsentUser := map[string]bool{}
	for _, m := range c.Messages {
		if m.Role == "user" && m.Unsent {
			unsentUser[m.ID] = true
		}
	}
	heldBehind := func(m Message) bool { return m.ParentID != nil && unsentUser[*m.ParentID] }
	mark := func(m Message) (errText string, notSent bool) {
		if m.Role != "user" {
			return "", false
		}
		if sentAgain(c, m) {
			return "", true
		}
		if m.Unsent && m.Refused != "" && !parents[m.ID] {
			// Refused before its turn was kept, or failed before a word of
			// its reply: why, as the page was told.
			return m.Refused, false
		}
		if !parents[m.ID] && !(m.Unsent && studios && (heldBehind(m) || m.Queued)) {
			return NoReplyNote, false
		}
		if m.Unsent && studios {
			return NotSentNote, false
		}
		return "", false
	}
	any := false
	for _, m := range c.Messages {
		if e, n := mark(m); e != "" || n {
			any = true
		}
	}
	if !any {
		return c
	}
	d := c.Clone()
	for i := range d.Messages {
		x := &d.Messages[i]
		x.Error, x.NotSent = mark(*x)
		x.Install = x.RefusedInstall && x.Error != "" && x.Error == x.Refused
	}
	return d
}

// Holder is a call held for someone: who may answer it.
type Holder struct{ ToolCallID, Viewer, ViewerName string }

// WithHolders is withHolders(c, viewerId).
func WithHolders(c *Conversation, held []Holder, viewerID string) *Conversation {
	others := map[string]string{}
	for _, h := range held {
		if h.Viewer != viewerID {
			others[h.ToolCallID] = h.ViewerName
		}
	}
	if len(others) == 0 {
		return c
	}
	d := c.Clone()
	for i := range d.Messages {
		for j := range d.Messages[i].Parts {
			p := &d.Messages[i].Parts[j]
			if name, ok := others[p.ID]; ok && p.Kind == "approval" && !p.Resolved {
				p.WaitingOn = name
			}
		}
	}
	return d
}

// WithOwnCommands is withOwnCommands(c, viewerId).
func WithOwnCommands(c *Conversation, viewerID string, authEnabled bool) *Conversation {
	ran := false
	for _, m := range c.Messages {
		for _, p := range m.Parts {
			if p.Kind == "tool_call" && (len(p.Gufi) > 0 || p.Listing != nil || p.Hits != nil) {
				ran = true
			}
		}
	}
	if !ran {
		return c
	}
	d := c.Clone()
	for i := range d.Messages {
		for j := range d.Messages[i].Parts {
			p := &d.Messages[i].Parts[j]
			if p.Kind != "tool_call" || (len(p.Gufi) == 0 && p.Listing == nil && p.Hits == nil) {
				continue
			}
			own := !authEnabled || (p.GufiViewer != "" && p.GufiViewer == viewerID)
			if !own {
				p.Gufi, p.Listing, p.Hits = nil, nil, nil
			}
			p.GufiViewer = ""
		}
	}
	return d
}

/* ---- a transcript saved to a library ---- */

// TranscriptName is the file a conversation's transcript is saved as in a
// library's chat-sessions/ folder: the day it started and the start of its
// id, so saving the chat again replaces the copy saved before.
func TranscriptName(c *Conversation) string {
	created := c.CreatedAt
	if len(created) > 10 {
		created = created[:10]
	}
	id := c.ID
	if len(id) > 8 {
		id = id[:8]
	}
	return created + "-" + id + ".md"
}

// OwnerTag is the label that names who a saved transcript belongs to,
// user-<name>; "" for a conversation with no owner.
func OwnerTag(c *Conversation) string {
	if c.OwnerName() == "" {
		return ""
	}
	return "user-" + ownerTagRe.ReplaceAllString(strings.ToLower(c.OwnerName()), "-")
}

var ownerTagRe = regexp.MustCompile(`[^a-z0-9_-]+`)

func sliceRunes(s string, n int) string {
	r := []rune(s)
	if len(r) > n {
		return string(r[:n])
	}
	return s
}

// sentAgain is whether m is a message of the person's that was not sent
// and whose copy, which its Retry sent at the end of the chat, c holds.
func sentAgain(c *Conversation, m Message) bool {
	return m.Role == "user" && m.Unsent && m.SentAgainAs != "" && slices.ContainsFunc(c.Messages, func(x Message) bool { return x.ID == m.SentAgainAs })
}

// againOut is, by id, the messages of the person's not sent whose copy the
// chat holds (sentAgain), and what answers them.
func againOut(c *Conversation) map[string]bool {
	return outWith(c, func(m Message) bool { return sentAgain(c, m) })
}

// notSaid is, by id, the messages a copy of the chat leaves out: one of the
// person's that was not sent whose copy the chat holds (sentAgain), one put
// away with Dismiss, and what answers either.
func notSaid(c *Conversation) map[string]bool {
	return outWith(c, func(m Message) bool { return sentAgain(c, m) || m.Role == "user" && m.Unsent && m.Dismissed })
}

// outWith is, by id, the messages of c that out names, and the assistant's
// that answer one of them.
func outWith(c *Conversation, out func(Message) bool) map[string]bool {
	ids := map[string]bool{}
	for _, m := range c.Messages {
		if out(m) {
			ids[m.ID] = true
		}
	}
	if len(ids) == 0 {
		return nil
	}
	for _, m := range c.Messages {
		if m.Role == "assistant" && m.ParentID != nil && ids[*m.ParentID] {
			ids[m.ID] = true
		}
	}
	return ids
}

// Transcript is a conversation as Markdown: its title, who started it and
// when, then each message of the user and the assistant, less what was not
// said (notSaid). A message of the person's that was not sent, and not
// sent again, is marked (not sent).
func Transcript(c *Conversation) string {
	firstUser := ""
	for _, m := range c.Messages {
		if m.Role == "user" {
			firstUser = m.Text()
			break
		}
	}
	title := "Untitled conversation"
	if c.Title != nil {
		title = *c.Title
	} else if firstUser != "" {
		title = sliceRunes(firstUser, 70)
	}
	started := c.CreatedAt
	if len(started) > 16 {
		started = started[:16]
	}
	started = strings.Replace(started, "T", " ", 1)
	by := ""
	if c.OwnerName() != "" {
		by = " by " + c.OwnerName()
	}
	lines := []string{"# " + title, "", fmt.Sprintf("Chat session %s, started %s%s.", c.ID, started, by), ""}
	out := notSaid(c)
	for _, m := range c.Messages {
		if m.Role != "user" && m.Role != "assistant" || out[m.ID] {
			continue
		}
		head := "User"
		if m.Role == "user" && m.Unsent {
			head = "User (not sent)"
		}
		if m.Role == "assistant" {
			head = "Assistant"
			if m.Model != nil && *m.Model != "" {
				head += " (" + *m.Model + ")"
			}
		}
		lines = append(lines, "## "+head, "")
		body := strings.TrimSpace(m.Text())
		if body == "" {
			body = "(empty)"
		}
		lines = append(lines, body, "")
	}
	return strings.Join(lines, "\n")
}

// Delete removes the conversations ids names that keep(c) allows; it
// returns the ids removed. A transcript someone saved to a library stays
// there: it is a file of that library now.
func (s *Store) Delete(ids map[string]bool, keep func(*Conversation) bool) []string {
	s.mu.Lock()
	var gone []*Conversation
	var rest []*Conversation
	for _, c := range s.load() {
		if ids[c.ID] && keep(c) {
			gone = append(gone, c)
		} else {
			rest = append(rest, c)
		}
	}
	if len(gone) > 0 {
		if rest == nil {
			rest = []*Conversation{}
		}
		s.all = rest
		s.persist()
	}
	var out []string
	for _, c := range gone {
		out = append(out, c.ID)
	}
	s.dropPikoSteersOf(out)
	s.mu.Unlock()
	return out
}

// MakeAt is the conversation id, made with owner, title and link where it
// is not there (a chat deleted in another tab of a Studio without sign-in,
// whose page goes on in it); one that is there is answered as it is.
func (s *Store) MakeAt(id, owner string, title *string, link *PWCodeLink) *Conversation {
	s.mu.Lock()
	defer s.mu.Unlock()
	if c := s.find(id); c != nil {
		return c
	}
	c := s.ownedChat(id, owner, iso(s.now()))
	c.Title = title
	if link != nil {
		c.PWCode = link.clone()
	}
	s.persist()
	return c
}

// Create is POST /api/chat/conversations's write.
func (s *Store) Create(title *string, owner string) *Conversation {
	now := iso(s.now())
	var o *string
	if owner != "" {
		o = strp(owner)
	}
	c := &Conversation{ID: UUID(), Title: title, Owner: o, CreatedAt: now, UpdatedAt: now, LastTurnAt: now, Messages: []Message{}}
	s.mu.Lock()
	defer s.mu.Unlock()
	all := append(s.load(), c)
	if len(all) > maxConversations {
		all = all[len(all)-maxConversations:]
	}
	s.all = all
	s.persist()
	return c.Clone()
}

// CreateWith makes a conversation that starts with msgs (each already
// linked to the one before) and runs in the pw code session link.
func (s *Store) CreateWith(title *string, owner string, msgs []Message, link *PWCodeLink) *Conversation {
	now := iso(s.now())
	var o *string
	if owner != "" {
		o = strp(owner)
	}
	if msgs == nil {
		msgs = []Message{}
	}
	c := &Conversation{ID: UUID(), Title: title, Owner: o, CreatedAt: now, UpdatedAt: now, Messages: msgs, PWCode: link.clone()}
	// Its last turn is the session's, where its messages say when.
	if c.LastTurnAt = c.lastMessageAt(); c.LastTurnAt == "" {
		c.LastTurnAt = now
	}
	if n := len(msgs); n > 0 {
		c.ActiveBranchID = strp(msgs[n-1].ID)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	all := append(s.load(), c)
	if len(all) > maxConversations {
		all = all[len(all)-maxConversations:]
	}
	s.all = all
	s.persist()
	return c.Clone()
}

// Rename sets a conversation's title; nil when it is gone.
func (s *Store) Rename(id string, title *string) *Conversation {
	s.mu.Lock()
	defer s.mu.Unlock()
	c := s.find(id)
	if c == nil {
		return nil
	}
	c.Title = title
	c.UpdatedAt = iso(s.now())
	s.persist()
	return c.Clone()
}

// SessionNamed keeps what a chat's session is called, read from the
// session: name is the one a person gave it, auto the one pw code gave it.
// The chat's title follows a name that changed there since it was last
// seen. A title a person chose here for a session no person has named
// stays, and waits to be given to the session (SessionName.Rename). It
// reports whether the title changed.
func (s *Store) SessionNamed(id, session, name, auto string) bool {
	seen := oneName(name)
	given := seen != ""
	if !given {
		seen = oneName(auto)
	}
	if seen == "" {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	c := s.find(id)
	if c == nil || c.PWCode == nil || c.PWCode.Session != session {
		return false
	}
	was := c.SessionName
	same := was != nil && was.Session == session
	if same {
		switch {
		case was.Seen == seen:
			if was.Was != "" {
				was.Was = ""
				s.persist()
			}
			return false
		case was.Given && (!given || seen == was.Was):
			// Read from a listing made before the name given from here.
			return false
		case was.Seen == "" && was.Rename != "":
			// The first look at it: the title waiting is the newer.
			was.Seen = seen
			s.persist()
			return false
		}
	}
	// The next one is a session of this chat's that has not been seen named
	// yet: the title is the chat's own unless it stood for a name.
	if !same && !given && !c.titleFollows() {
		c.SessionName = &SessionName{Session: session, Seen: seen, Rename: *c.Title}
		s.persist()
		return false
	}
	changed := c.Title == nil || *c.Title != seen
	c.Title = strp(seen)
	c.SessionName = &SessionName{Session: session, Seen: seen}
	s.persist()
	return changed
}

// TitleGiven keeps how a title given here stands with the chat's session:
// sent, the session took it; else it waits to be.
func (s *Store) TitleGiven(id, session, title string, sent bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	c := s.find(id)
	if c == nil || c.PWCode == nil || c.PWCode.Session != session {
		return
	}
	n := SessionName{Session: session}
	if was := c.SessionName; was != nil && was.Session == session {
		n = *was
	}
	if sent {
		if now := oneName(title); now != n.Seen {
			n.Was, n.Seen = n.Seen, now
		}
		n.Rename, n.Given = "", true
	} else {
		n.Rename = title
	}
	c.SessionName = &n
	s.persist()
}

// SetTitle sets a conversation's title, leaving its place in the list.
func (s *Store) SetTitle(id, title string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if c := s.find(id); c != nil && (c.Title == nil || *c.Title != title) {
		c.Title = strp(title)
		s.persist()
	}
}

// Titles is every conversation's title, by id.
func (s *Store) Titles() map[string]string {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := map[string]string{}
	for _, c := range s.load() {
		if c.Title != nil {
			out[c.ID] = *c.Title
		} else {
			out[c.ID] = ""
		}
	}
	return out
}

// SetPWCode records (or, with nil, forgets) the pw code session a
// conversation runs in; false when the conversation is gone. It is for a
// session new to the conversation: what is kept of the one it has is
// changed by UpdatePWCode.
func (s *Store) SetPWCode(id string, link *PWCodeLink) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	c := s.find(id)
	if c == nil {
		return false
	}
	c.PWCode = link.clone()
	s.persist()
	return true
}

// UpdatePWCode changes what a conversation keeps of its pw code session,
// and answers it as it is then. change is given the link as it is now, not
// as the caller read it: turns, the view's requests and messages run at
// once, so each sets only the fields it means to. It must not call the
// store. nil when the conversation is gone, or runs in a session other than
// the one named, whose link is left alone.
func (s *Store) UpdatePWCode(id, session string, change func(l *PWCodeLink)) *PWCodeLink {
	s.mu.Lock()
	defer s.mu.Unlock()
	c := s.find(id)
	if c == nil || c.PWCode == nil || c.PWCode.Session != session {
		return nil
	}
	l := c.PWCode.clone()
	change(l)
	if !reflect.DeepEqual(l, c.PWCode) {
		c.PWCode = l
		s.persist()
	}
	return l.clone()
}

// UpdateHarness changes what a conversation keeps of the session outside
// harness id has for it, made where it keeps none of that harness, and
// answers it as it is then. As with UpdatePWCode, change is given the link
// as it is now and sets only the fields it means to: two turns may run at
// once. nil when the conversation is gone.
func (s *Store) UpdateHarness(conversationID, id string, change func(l *HarnessLink)) *HarnessLink {
	s.mu.Lock()
	defer s.mu.Unlock()
	c := s.find(conversationID)
	if c == nil {
		return nil
	}
	l := HarnessLink{ID: id}
	if c.Harness != nil && c.Harness.ID == id {
		l = *c.Harness
	}
	change(&l)
	if c.Harness == nil || !reflect.DeepEqual(l, *c.Harness) {
		kept := l
		c.Harness = &kept
		s.persist()
	}
	return &l
}

// SetEngine keeps what answers a conversation ("pwcode", "studio" or an
// outside harness's id); false when the conversation is gone.
func (s *Store) SetEngine(id, engine string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	c := s.find(id)
	if c == nil {
		return false
	}
	if c.Engine != engine {
		c.Engine = engine
		s.persist()
	}
	return true
}

// Sorted is the conversations newest first by their last turn (LastTurn).
func Sorted(cs []*Conversation) []*Conversation {
	at := make(map[*Conversation]time.Time, len(cs))
	for _, c := range cs {
		at[c] = whenOf(c.LastTurn())
	}
	sort.SliceStable(cs, func(i, j int) bool { return at[cs[i]].After(at[cs[j]]) })
	return cs
}

// LastTurn is when the chat's last turn was: the later of LastTurnAt and
// the time of its last message that is not a note, else when it changed,
// else when it was made. The messages count as well: a chat used on an
// older version (after a roll back) has messages newer than the
// LastTurnAt it kept, and a chat kept before LastTurnAt was has messages
// only. It is worked out as it is read, so no chat is written again for it.
func (c *Conversation) LastTurn() string {
	at, msg := c.LastTurnAt, c.lastMessageAt()
	if at == "" || msg != "" && whenOf(msg).After(whenOf(at)) {
		at = msg
	}
	if at != "" {
		return at
	}
	if c.UpdatedAt != "" {
		return c.UpdatedAt
	}
	return c.CreatedAt
}

// lastMessageAt is the time of the chat's latest message that is not a
// note; "" where none says one.
func (c *Conversation) lastMessageAt() string {
	last, lastAt := "", time.Time{}
	for _, m := range c.Messages {
		if strings.HasPrefix(m.ID, "note-") || m.Timestamp == "" {
			continue
		}
		if t := whenOf(m.Timestamp); last == "" || t.After(lastAt) {
			last, lastAt = m.Timestamp, t
		}
	}
	return last
}

// turned keeps at, a turn's time, as the chat's last turn where it is
// later than the one kept (LastTurn weighs the messages too).
func (c *Conversation) turned(at string) {
	if at != "" && (c.LastTurnAt == "" || whenOf(at).After(whenOf(c.LastTurnAt))) {
		c.LastTurnAt = at
	}
}

// whenOf is the time at says; the zero time where it says none.
func whenOf(at string) time.Time {
	t, _ := time.Parse(time.RFC3339Nano, at)
	return t
}

const b36 = "0123456789abcdefghijklmnopqrstuvwxyz"

func base36(n int64) string {
	if n == 0 {
		return "0"
	}
	var b []byte
	for n > 0 {
		b = append([]byte{b36[n%36]}, b...)
		n /= 36
	}
	return string(b)
}

func randBase36(n int) string {
	b := make([]byte, n)
	r := make([]byte, n)
	_, _ = rand.Read(r)
	for i := range b {
		b[i] = b36[int(r[i])%36]
	}
	return string(b)
}
